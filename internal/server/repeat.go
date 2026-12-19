package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/layout"
)

const maxRepeatedPanels = 256

// resolveRepeats expands whole stacks into responsive rows. The same bound
// panels and layout are used by browsers, exports and display clients.
func (s *Server) resolveRepeats(ctx context.Context, v Viewer, e *Expanded, p evalParams) {
	var walk func([]layout.Item) []layout.Item
	walk = func(items []layout.Item) []layout.Item {
		var out []layout.Item
		for _, it := range items {
			if r := e.Repeats[it.ID]; r != nil {
				out = append(out, s.expandRepeat(ctx, v, e, r, p)...)
			} else if it.Row != nil {
				it.Row = &layout.Row{Children: walk(it.Row.Children)}
				out = append(out, it)
			} else {
				out = append(out, it)
			}
		}
		return out
	}
	e.Layout = walk(e.Layout)
}

func (s *Server) expandRepeat(ctx context.Context, v Viewer, e *Expanded, t *repeatTemplate, p evalParams) []layout.Item {
	id, r := t.Item.ID, t.Item.Repeat
	fail := func(kind, message string) []layout.Item {
		e.Panels[id] = &Panel{ID: id, ErrorKind: kind, Error: message}
		e.Order = append(e.Order, id)
		return []layout.Item{{ID: id, Height: t.Item.Height, Weight: t.Item.Weight}}
	}
	// Required inputs gate discovery as well as chart evaluation.
	for _, variable := range e.Dashboard.Spec.Variables {
		if variable.Required && len(p.Vars[variable.Label]) == 0 {
			return fail(frame.ErrInput, "Choose a "+variable.Label+" above.")
		}
	}
	values, err := s.repeatValues(ctx, v, t, p)
	if err != nil {
		return fail(frame.ErrUpstream, "Discovering "+r.By+": "+err.Error())
	}
	if len(values) == 0 {
		return fail(frame.ErrInput, "No "+r.By+" values match the current selection and time range.")
	}
	if len(t.Expanded.Order) == 0 {
		return fail(frame.ErrConfig, "Repeat stack has no charts.")
	}
	if len(e.Order)+len(values)*len(t.Expanded.Order) > maxRepeatedPanels {
		return fail(frame.ErrLimit, fmt.Sprintf("Repetition exceeds %d panels; narrow the dashboard selection.", maxRepeatedPanels))
	}
	names := s.repeatNames(ctx, v, t, p)
	columns := r.Columns
	if columns <= 0 {
		columns = 1
	}
	var rows []layout.Item
	for start := 0; start < len(values); start += columns {
		var groups []layout.Item
		for _, value := range values[start:min(start+columns, len(values))] {
			name := names[value]
			if name == "" {
				name = value
			}
			prefix := id + "~" + base64.RawURLEncoding.EncodeToString([]byte(value)) + "~"
			for _, templateID := range t.Expanded.Order {
				pn := *t.Expanded.Panels[templateID]
				pn.ID = prefix + templateID
				pn.Bindings = map[string][]string{r.By: {value}}
				if pn.Spec != nil {
					spec := *pn.Spec
					title := spec.Title
					if title == "" && spec.Metric != nil {
						title = spec.Metric.Name
					}
					spec.Title = title + " · " + name
					pn.Spec = &spec
					if pinsLabel(&spec, r.By) {
						pn.Error = fmt.Sprintf("Chart pins label %q which repeat also binds", r.By)
					}
				}
				e.Panels[pn.ID] = &pn
				e.Order = append(e.Order, pn.ID)
			}
			stack := cloneRepeatLayout(t.Expanded.Layout, prefix, t.Item.Height)
			stack = append([]layout.Item{{Heading: name}}, stack...)
			groups = append(groups, layout.Item{Stack: stack})
		}
		rows = append(rows, layout.Item{Row: &layout.Row{Children: groups}, Weight: t.Item.Weight})
	}
	return rows
}

// repeatNames uses the charts' authorized info joins for presentation only.
// Bindings, panel IDs and links retain the original label value.
func (s *Server) repeatNames(ctx context.Context, v Viewer, t *repeatTemplate, p evalParams) map[string]string {
	names := map[string]string{}
	labelSets := map[string]map[string]string{}
	ambiguous := map[string]bool{}
	queried := map[string]bool{}
	for _, id := range t.Expanded.Order {
		pn := t.Expanded.Panels[id]
		if pn.Spec == nil || pn.Spec.Enrich == nil || len(pn.Spec.Enrich.Keys) != 1 || pn.Spec.Enrich.Keys[0] != t.Item.Repeat.By {
			continue
		}
		src, err := s.Registry.Source(ctx, pn.Ref)
		if err != nil {
			continue
		}
		cat, err := src.Catalog(ctx)
		if err != nil {
			continue
		}
		plan, err := compile.Compile(&compile.Request{Spec: pn.Spec, Catalog: cat, Vars: p.Vars, Scope: v.Scope, Step: StepForMinimum(p.Range, p.Width, src.MinStep), Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) }})
		if err != nil || plan.Enrich == nil {
			continue
		}
		key := pn.Ref.String() + "\x00" + plan.Enrich.Expr + "\x00" + strings.Join(plan.Enrich.Labels, ",")
		if queried[key] {
			continue
		}
		queried[key] = true
		info, _, err := s.Engine.Instant(ctx, pn.Ref.String(), src.Client, plan.Enrich.Expr, p.Now, time.Minute)
		if err != nil {
			continue
		}
		for _, sample := range info {
			value := sample.Labels[t.Item.Repeat.By]
			labels := map[string]string{t.Item.Repeat.By: value}
			for _, label := range plan.Enrich.Labels {
				labels[label] = sample.Labels[label]
			}
			if value == "" {
				continue
			}
			if old, ok := labelSets[value]; ok {
				if labelpolicy.MergeLabels(old, labels) {
					ambiguous[value] = true
				}
			} else {
				labelSets[value] = labels
			}
		}
	}
	var values []string
	for value := range labelSets {
		values = append(values, value)
	}
	sort.Strings(values)
	sets := make([]map[string]string, len(values))
	for i, value := range values {
		if ambiguous[value] {
			sets[i] = map[string]string{t.Item.Repeat.By: value}
		} else {
			sets[i] = labelSets[value]
		}
	}
	preferred := labelpolicy.PreferredNames(sets, []string{"name", "hostname", "instance"})
	for i, value := range values {
		if preferred[i] != "" {
			names[value] = preferred[i]
		}
	}

	return names
}

func cloneRepeatLayout(items []layout.Item, prefix string, height int) []layout.Item {
	out := make([]layout.Item, len(items))
	for i, it := range items {
		if it.Row != nil {
			it.Row = &layout.Row{Children: cloneRepeatLayout(it.Row.Children, prefix, height)}
		} else if it.ID != "" {
			it.ID = prefix + it.ID
			if it.Height == 0 {
				it.Height = height
			}
		}
		out[i] = it
	}
	return out
}

func pinsLabel(spec *v1alpha1.ChartSpec, label string) bool {
	if _, ok := spec.Match[label]; ok {
		return true
	}
	for _, series := range spec.Series {
		if _, ok := series.Match[label]; ok {
			return true
		}
	}
	return false
}

// repeatValues uses chart matchers, dashboard variables, the selected time
// range and viewer scope. An explicit source may drive groups of mixed charts;
// otherwise values are the union of the repeated charts' families.
func (s *Server) repeatValues(ctx context.Context, v Viewer, t *repeatTemplate, p evalParams) ([]string, error) {
	r := t.Item.Repeat
	panels := make([]*Panel, 0, len(t.Expanded.Order))
	if r.Source != nil {
		ref, err := s.promRef(nil, v1alpha1.SourceReference(t.Expanded.Dashboard.Spec.PrometheusRef, t.Expanded.Dashboard.Spec.DataSourceRef))
		if err != nil {
			return nil, err
		}
		panels = append(panels, &Panel{Ref: ref, Spec: &v1alpha1.ChartSpec{Metric: r.Source}})
	} else {
		for _, id := range t.Expanded.Order {
			panels = append(panels, t.Expanded.Panels[id])
		}
	}
	seen, queried := map[string]bool{}, map[string]bool{}
	for _, pn := range panels {
		if pn.Error != "" {
			return nil, fmt.Errorf("%s", pn.Error)
		}
		if pn.Spec == nil {
			continue
		}
		src, err := s.Registry.Source(ctx, pn.Ref)
		if err != nil {
			return nil, err
		}
		cat, err := src.Catalog(ctx)
		if err != nil {
			return nil, err
		}
		// External labels are routing context, not dimensions of local series.
		for label, values := range p.Vars {
			if ext, ok := cat.ExternalLabels[label]; ok && len(values) > 0 && !slices.Contains(values, ext) {
				return nil, nil
			}
		}
		if _, external := cat.ExternalLabels[r.By]; external {
			return nil, fmt.Errorf("cannot repeat by external label %q", r.By)
		}
		var families []v1alpha1.FamilyRef
		for _, source := range pn.Spec.Families() {
			families = append(families, cat.FamilyRefs(source.Job, source.Name)...)
		}
		for _, f := range families {
			fam, ok := cat.Family(f.Job, f.Name)
			if !ok {
				return nil, fmt.Errorf("family %s is not discovered", f.String())
			}
			metric := fam.Metric()
			if fam.Kind == catalog.KindHeatmap && fam.Encoding == "classic" {
				metric += "_bucket"
			}
			if names := s.labelNames(ctx, src, f.Job, metric); names != nil && !names[r.By] {
				continue
			}
			sel, err := compile.Selector(&compile.Request{Spec: pn.Spec, Catalog: cat, Vars: p.Vars, Scope: v.Scope,
				Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) },
			}, f.Job, f.Name)
			if err != nil {
				return nil, err
			}
			key := pn.Ref.String() + "\x00" + sel
			if queried[key] {
				continue
			}
			queried[key] = true
			values, err := s.discoveredValues(ctx, src, r.By, []string{sel}, p)
			if err != nil {
				return nil, err
			}
			for _, value := range values {
				if value != "" && (len(p.Vars[r.By]) == 0 || slices.Contains(p.Vars[r.By], value)) {
					seen[value] = true
				}
			}
		}
	}
	values := v1alpha1.SortedKeys(seen)
	// Numeric runs sort by magnitude: ether2 precedes ether10. No metric
	// values or display weights participate in this stable default ordering.
	sort.Slice(values, func(i, j int) bool { return naturalLess(values[i], values[j]) })
	return values, nil
}

func naturalLess(a, b string) bool {
	for len(a) > 0 && len(b) > 0 {
		if a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
			i, j := 0, 0
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			if i != j {
				return i < j
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}
