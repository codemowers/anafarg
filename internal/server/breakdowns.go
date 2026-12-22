package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/render"
	"golang.org/x/sync/errgroup"
)

// sourceBreakdowns discovers labels from the primary source before the chart's
// aggregation, while preserving its matches, where filters and viewer scope.
func (s *Server) sourceBreakdowns(ctx context.Context, v Viewer, spec *v1alpha1.ChartSpec, ref v1alpha1.ObjectRef, p evalParams) ([]splitLabel, map[string][]string, error) {
	families := spec.Families()
	if len(families) == 0 {
		return nil, nil, nil
	}
	family := families[0]
	primary := &v1alpha1.ChartSpec{Metric: &family, Match: map[string]v1alpha1.Matcher{}, Where: spec.Where, View: spec.View, Quantile: spec.Quantile}
	for k, value := range spec.Match {
		primary.Match[k] = value
	}
	if len(spec.Series) > 0 {
		for k, value := range spec.Series[0].Match {
			primary.Match[k] = value
		}
		if spec.Series[0].Where != nil {
			primary.Where = spec.Series[0].Where
		}
	}
	src, err := s.Registry.Source(ctx, ref)
	if err != nil {
		return nil, nil, err
	}
	cat, err := src.Catalog(ctx)
	if err != nil {
		return nil, nil, err
	}
	req := &compile.Request{Spec: primary, Catalog: cat, Scope: v.Scope, Vars: p.Vars, Step: StepForMinimum(p.Range, p.Width, src.MinStep), Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) }}
	// An all-jobs source, such as ALERTS, discovers labels across every job
	// that has the family.
	refs := cat.FamilyRefs(family.Job, family.Name)
	if len(refs) == 0 {
		return nil, nil, nil
	}
	var selectors []string
	for _, ref := range refs {
		selector, err := compile.Selector(req, ref.Job, ref.Name)
		if err != nil {
			return nil, nil, err
		}
		selectors = append(selectors, selector)
	}
	names, err := src.Client.LabelNames(ctx, selectors, p.Now.Add(-p.Range), p.Now)
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	for _, name := range names {
		if labelNameRe.MatchString(name) && (name == "job" || !labelpolicy.Transport(name)) && name != "le" && name != "id" && name != "uid" && name != "image_id" {
			keys = append(keys, name)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := labelpolicy.Rank(keys[i]), labelpolicy.Rank(keys[j])
		if a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
	if len(keys) > 24 {
		keys = keys[:24]
	}
	if len(keys) == 0 {
		return nil, nil, nil
	}
	f, _ := cat.Family(refs[0].Job, refs[0].Name)
	if f != nil && f.Kind == catalog.KindHeatmap {
		primary.Aggregate = &v1alpha1.Aggregate{Op: "sum", By: keys}
	}
	plan, err := compile.Compile(req)
	if err != nil {
		return nil, nil, err
	}
	values := map[string]map[string]bool{}
	for _, query := range plan.Queries {
		expr := "group by (" + strings.Join(keys, ",") + ") (" + query.Expr + ")"
		if err := compile.Check(expr, cat, v.Scope); err != nil {
			return nil, nil, err
		}
		// Return one presence sample per label set instead of transferring the
		// entire raw history just to populate controls. Keep the same query
		// filters and time window, including information-metric predicates.
		step := max(req.Step, src.MinStep)
		expr = "group by (" + strings.Join(keys, ",") + ") (count_over_time((" + query.Expr + ")[" + fmt.Sprintf("%dms:%dms", p.Range.Milliseconds(), step.Milliseconds()) + "]))"
		if err := compile.Check(expr, cat, v.Scope); err != nil {
			return nil, nil, err
		}
		rows, warnings, err := s.Engine.Instant(ctx, ref.String(), src.Client, expr, p.Now, 15*time.Second)
		if err != nil {
			return nil, nil, err
		}
		if len(warnings) > 0 {
			return nil, nil, fmt.Errorf("incomplete label discovery: %s", strings.Join(warnings, "; "))
		}
		for _, row := range rows {
			for _, key := range keys {
				if value := row.Labels[key]; value != "" {
					if values[key] == nil {
						values[key] = map[string]bool{}
					}
					values[key][value] = true
				}
			}
		}
	}
	var labels []splitLabel
	choices := map[string][]string{}
	for _, key := range keys {
		if len(values[key]) == 0 {
			continue
		}
		labels = append(labels, splitLabel{Name: key, Count: len(values[key])})
		for value := range values[key] {
			choices[key] = append(choices[key], value)
		}
		sort.Slice(choices[key], func(i, j int) bool { return naturalLess(choices[key][i], choices[key][j]) })
	}
	return labels, choices, nil
}

func stackBySpec(original *v1alpha1.ChartSpec, label string) *v1alpha1.ChartSpec {
	data, _ := json.Marshal(original)
	var spec v1alpha1.ChartSpec
	_ = json.Unmarshal(data, &spec)
	keep := func(a *v1alpha1.Aggregate) *v1alpha1.Aggregate {
		op := "sum"
		if a != nil {
			op = a.Op
		}
		return &v1alpha1.Aggregate{Op: op, By: []string{label}}
	}
	spec.Aggregate = keep(spec.Aggregate)
	if spec.Then != nil {
		spec.Then = keep(spec.Then)
	}
	for i := range spec.Series {
		if spec.Series[i].Aggregate != nil {
			spec.Series[i].Aggregate = keep(spec.Series[i].Aggregate)
		}
	}
	spec.Stack = true
	spec.Render = "area"
	spec.Duration = nil
	spec.Legend = []string{label}
	spec.ColorBy = []string{label}
	return &spec
}

func (s *Server) chartDetailResult(r *http.Request, v Viewer, spec *v1alpha1.ChartSpec, ref v1alpha1.ObjectRef, style panel.Style, p evalParams, f *frame.Frame, width, height float64, prefix string) panelResponse {
	if r.URL.Query().Get("split") == "" || f.Error != nil || f.Stale {
		return s.panelResult(r, f, width, height, prefix)
	}
	labels, choices, err := s.sourceBreakdowns(r.Context(), v, spec, ref, p)
	if err != nil {
		copy := *f
		copy.Warnings = append(append([]string{}, f.Warnings...), "Label controls: "+err.Error())
		return s.panelResult(r, &copy, width, height, prefix)
	}
	numeric := f.Kind == catalog.KindLine || f.Kind == catalog.KindRate
	stack := r.URL.Query().Get("stack-by")
	if stack != "" {
		if !numeric || !labelNameRe.MatchString(stack) || len(choices[stack]) == 0 {
			return s.panelResult(r, errorFrame(f.ID, f.Title, frame.ErrInput, "Choose an available numeric-series label to stack.", p.Now), width, height, prefix)
		}
		spec = stackBySpec(spec, stack)
		f = s.EvalChart(r.Context(), v, f.ID, spec, ref, style, p)
	}
	split := r.URL.Query().Get("split")
	if split == "auto" && f.Heatmap != nil && len(choices["instance"]) > 1 {
		split = "instance"
	}
	request := r.Clone(r.Context())
	u := *r.URL
	request.URL = &u
	query := u.Query()
	sourceSplit := split != "auto" && split != "none" && !strings.Contains(split, ",") && len(choices[split]) > 0
	if sourceSplit {
		query.Set("split", "none")
		request.URL.RawQuery = query.Encode()
	}
	result := s.panelResult(request, f, width, height, prefix)
	if result.Details == nil {
		return result
	}
	// Include output-only/enriched labels as well as source labels.
	seen := map[string]bool{}
	for _, label := range labels {
		seen[label.Name] = true
	}
	for _, label := range result.Details.Labels {
		if !seen[label.Name] {
			labels = append(labels, label)
		}
	}
	result.Details.Labels = labels
	if numeric {
		result.Details.StackLabels = labels
		result.Details.StackBy = stack
	}
	if !sourceSplit {
		return result
	}
	if f.Heatmap != nil && len(choices["instance"]) > 1 {
		result.Details.Suggested = []string{"instance"}
	}
	result.Details.Split = []string{split}
	result.Details.Groups = nil
	values := choices[split]
	result.Details.MoreGroups = max(0, len(values)-24)
	result.Details.Groups = make([]panelGroup, min(len(values), 24))
	g, ctx := errgroup.WithContext(r.Context())
	g.SetLimit(4)
	for i, value := range values[:min(len(values), 24)] {
		g.Go(func() error {
			bound := p
			bound.Vars = map[string][]string{}
			for key, selected := range p.Vars {
				bound.Vars[key] = selected
			}
			bound.Vars[split] = []string{value}
			fr := s.EvalChart(ctx, v, fmt.Sprintf("%sg%d", f.ID, i), spec, ref, style, bound)
			fr.HideGroups([]string{split})
			fr.Title = split + "=" + value
			if split == "instance" && fr.Heatmap != nil && len(fr.Heatmap.LabelSets) == 1 {
				labels := fr.Heatmap.LabelSets[0]
				if labels["name"] != "" {
					fr.Title = labels["name"] + " · " + value
				}
				if labels["hostname"] != "" && labels["hostname"] != labels["name"] {
					fr.Title += " · " + labels["hostname"]
				}
			}
			options := s.options(r)
			options.HideHeader = true
			svg, geometry := render.FrameSVG(fr, width, height, options, fmt.Sprintf("%sg%d", prefix, i))
			result.Details.Groups[i] = panelGroup{Labels: map[string]string{split: value}, ID: fr.ID, Title: fr.Title, SVG: string(svg), Geometry: geometry, Height: height, Frame: fr}
			return nil
		})
	}
	_ = g.Wait()
	return result
}
