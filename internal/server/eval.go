package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/layout"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/render"
	"golang.org/x/sync/errgroup"
)

// Viewer is who a rendering is for.
type Viewer struct {
	Identity *auth.Identity
	Scope    compile.Scope
}

// Panel is one expanded dashboard leaf.
type Panel struct {
	ID        string
	Spec      *v1alpha1.ChartSpec
	ChartRef  string
	Error     string
	ErrorKind string
	Ref       v1alpha1.ObjectRef
	Bindings  map[string][]string
}

// Expanded is a dashboard with references and catalog items resolved.
type Expanded struct {
	Dashboard *v1alpha1.ClusterDashboard
	Layout    []layout.Item
	Panels    map[string]*Panel
	Order     []string
	Repeats   map[string]*repeatTemplate
}

type repeatTemplate struct {
	Item     v1alpha1.LayoutItem
	Expanded *Expanded
}

var labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (s *Server) promRef(chart, dashboard *v1alpha1.ObjectRef) (v1alpha1.ObjectRef, error) {
	switch {
	case chart != nil:
		return *chart, nil
	case dashboard != nil:
		return *dashboard, nil
	case s.DefaultPrometheus != nil:
		return *s.DefaultPrometheus, nil
	}
	return v1alpha1.ObjectRef{}, errors.New("no prometheusRef on the chart or dashboard, and no default is configured")
}

// expand resolves chart references and catalog items.
func (s *Server) expand(ctx context.Context, d *v1alpha1.ClusterDashboard) *Expanded {
	return s.expandItems(ctx, d, d.Spec.Layout.Stack)
}

func (s *Server) expandItems(ctx context.Context, d *v1alpha1.ClusterDashboard, items []v1alpha1.LayoutItem) *Expanded {
	e := &Expanded{Dashboard: d, Panels: map[string]*Panel{}, Repeats: map[string]*repeatTemplate{}}
	catalogs := map[v1alpha1.ObjectRef]*catalog.Catalog{}
	discovered := func(ref v1alpha1.ObjectRef) *catalog.Catalog {
		c, ok := catalogs[ref]
		if !ok && s.Registry != nil {
			if src, err := s.Registry.Source(ctx, ref); err == nil {
				c, _ = src.Catalog(ctx)
			}
			catalogs[ref] = c
		}
		return c
	}
	var walk func(items []v1alpha1.LayoutItem) []layout.Item
	walk = func(items []v1alpha1.LayoutItem) []layout.Item {
		var out []layout.Item
		for _, source := range items {
			it := layout.Item{ID: source.PanelID(), Height: source.Height, Weight: source.Weight, Heading: source.Heading}
			switch {
			case source.Repeat != nil:
				e.Repeats[it.ID] = &repeatTemplate{Item: source, Expanded: s.expandItems(ctx, d, source.Repeat.Stack)}
				out = append(out, it)
			case source.Row != nil:
				it.Row = &layout.Row{Children: walk(source.Row.Children)}
				if len(it.Row.Children) > 0 {
					out = append(out, it)
				}
			case source.Catalog != nil:
				out = append(out, s.expandCatalog(ctx, e, d, source)...)
			case source.ChartRef != "" || source.Chart != nil:
				p := &Panel{ID: it.ID, ChartRef: source.ChartRef}
				if source.ChartRef != "" {
					c, ok := s.Store.Chart(source.ChartRef)
					if !ok {
						p.Error = fmt.Sprintf("ClusterChart %q does not exist", source.ChartRef)
					} else {
						spec := c.Spec
						p.Spec = &spec
					}
				} else {
					spec := *source.Chart
					p.Spec = &spec
				}
				if p.Spec != nil {
					ref, err := s.promRef(v1alpha1.SourceReference(p.Spec.PrometheusRef, p.Spec.DataSourceRef), v1alpha1.SourceReference(d.Spec.PrometheusRef, d.Spec.DataSourceRef))
					if err != nil {
						p.Error = err.Error()
					}
					p.Ref = ref
					if p.Spec.Title == "" && source.ChartRef != "" {
						p.Spec.Title = source.ChartRef
					}
					if err == nil && onlyOptionalSeries(p.Spec) && optionalSeriesMissing(p.Spec, discovered(ref)) {
						continue
					}
				}
				e.Panels[it.ID] = p
				e.Order = append(e.Order, it.ID)
				out = append(out, it)
			default:
				out = append(out, it)
			}
		}
		return withoutEmptyHeadings(out)
	}
	e.Layout = walk(items)
	return e
}

// optionalSeriesMissing reports a chart made only of optional series, none of
// which is discovered. Such a panel is hidden instead of showing an error.
// Unknown discovery (nil catalog) never hides a panel.
func optionalSeriesMissing(spec *v1alpha1.ChartSpec, c *catalog.Catalog) bool {
	if c == nil || !onlyOptionalSeries(spec) {
		return false
	}
	exists := func(f v1alpha1.FamilyRef) bool {
		for _, ref := range c.FamilyRefs(f.Job, f.Name) {
			if _, ok := c.Family(ref.Job, ref.Name); ok {
				return true
			}
		}
		return false
	}
	for _, series := range spec.Series {
		if series.Combine == nil {
			if exists(v1alpha1.FamilyRef{Job: series.Job, Name: series.Name}) {
				return false
			}
			continue
		}
		complete := true
		for _, f := range series.Combine.Of {
			complete = complete && exists(f)
		}
		if complete {
			return false
		}
	}
	return true
}

// onlyOptionalSeries is checked before discovery, so other charts cost nothing.
func onlyOptionalSeries(spec *v1alpha1.ChartSpec) bool {
	if len(spec.Series) == 0 || spec.Metric != nil || spec.Combine != nil || len(spec.Meters) > 0 || spec.Geo != nil {
		return false
	}
	for _, series := range spec.Series {
		if !series.Optional {
			return false
		}
	}
	return true
}

// withoutEmptyHeadings drops headings whose section has no remaining items.
func withoutEmptyHeadings(items []layout.Item) []layout.Item {
	out := make([]layout.Item, 0, len(items))
	for i, it := range items {
		if it.Heading != "" && (i+1 == len(items) || items[i+1].Heading != "") {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (s *Server) expandCatalog(ctx context.Context, e *Expanded, d *v1alpha1.ClusterDashboard, it v1alpha1.LayoutItem) []layout.Item {
	cat := it.Catalog
	ref, err := s.promRef(nil, v1alpha1.SourceReference(d.Spec.PrometheusRef, d.Spec.DataSourceRef))
	if err != nil {
		return nil
	}
	src, err := s.Registry.Source(ctx, ref)
	if err != nil {
		return nil
	}
	c, err := src.Catalog(ctx)
	if err != nil {
		return nil
	}
	var names []string
	for name, f := range c.Families[cat.Job] {
		if f.Kind == catalog.KindUnsupported || f.Kind == catalog.KindInfo {
			continue
		}
		if len(cat.Types) > 0 && !slices.Contains(cat.Types, f.Kind) {
			continue
		}
		match := len(cat.Include) == 0
		for _, g := range cat.Include {
			if ok, _ := path.Match(g, name); ok {
				match = true
			}
		}
		if match {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	limit := cat.Limit
	if limit <= 0 || limit > 48 {
		limit = 48
	}
	if len(names) > limit {
		names = names[:limit]
	}
	var children []layout.Item
	for _, name := range names {
		id := it.ID + "-" + name
		spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: cat.Job, Name: name}}
		e.Panels[id] = &Panel{ID: id, Spec: spec, Ref: ref}
		e.Order = append(e.Order, id)
		children = append(children, layout.Item{ID: id, Height: it.Height})
	}
	if len(children) == 0 {
		return nil
	}
	return []layout.Item{{Row: &layout.Row{Children: children}, Weight: it.Weight}}
}

// Request parameters common to evaluations.
type evalParams struct {
	Dataset       string
	RangeExplicit bool
	Fixed         bool // Query a historical interval instead of following the clock.
	Vars          map[string][]string
	Range         time.Duration
	Width         float64
	Now           time.Time
}

var niceSteps = []time.Duration{
	time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second,
	15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute,
	10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour,
	6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// StepFor picks a nice step giving about one point per two pixels.
func StepFor(span time.Duration, width float64) time.Duration {
	return StepForMinimum(span, width, 15*time.Second)
}
func StepForMinimum(span time.Duration, width float64, minimum time.Duration) time.Duration {
	if minimum <= 0 {
		minimum = 15 * time.Second
	}
	if width < 100 {
		width = 100
	}
	raw := time.Duration(float64(span) / (width / 2))
	for _, s := range niceSteps {
		if s >= raw && s >= minimum {
			return s
		}
	}
	return niceSteps[len(niceSteps)-1]
}

func errorFrame(id, title, kind, msg string, now time.Time) *frame.Frame {
	return &frame.Frame{ID: id, Title: title, Error: &frame.Error{Kind: kind, Message: msg}, EvaluatedAt: now.UnixMilli()}
}

// lastGood remembers the last successful frame per evaluation key.
type lastGood struct {
	mu sync.Mutex
	m  map[string]lastFrame
}

type lastFrame struct {
	f  *frame.Frame
	at time.Time
}

func (l *lastGood) get(key string) *frame.Frame {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v, ok := l.m[key]; ok && time.Since(v.at) < 30*time.Minute {
		return v.f
	}
	return nil
}

func (l *lastGood) put(key string, f *frame.Frame) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil || len(l.m) > 5000 {
		l.m = map[string]lastFrame{}
	}
	l.m[key] = lastFrame{f, time.Now()}
}

// labelNames lists label names of one family, cached.
func (s *Server) labelNames(ctx context.Context, src *catalog.Source, job, metric string) map[string]bool {
	key := src.Ref.String() + "\x00" + job + "\x00" + metric
	s.labelsMu.Lock()
	if v, ok := s.labels[key]; ok && time.Since(v.at) < 10*time.Minute {
		s.labelsMu.Unlock()
		return v.names
	}
	s.labelsMu.Unlock()
	now := time.Now()
	names, err := src.Client.LabelNames(ctx, []string{metric + `{job="` + strings.ReplaceAll(job, `"`, `\"`) + `"}`}, now.Add(-time.Hour), now)
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	s.labelsMu.Lock()
	if s.labels == nil {
		s.labels = map[string]labelEntry{}
	}
	s.labels[key] = labelEntry{names: set, at: time.Now()}
	s.labelsMu.Unlock()
	return set
}

type labelEntry struct {
	names map[string]bool
	at    time.Time
}

// tenantScoped reports whether a chart reads a tenant-scoped job.
func tenantScoped(spec *v1alpha1.ChartSpec, cat *catalog.Catalog) bool {
	for _, f := range spec.Families() {
		for _, ref := range cat.FamilyRefs(f.Job, f.Name) {
			if j, ok := cat.Jobs[ref.Job]; ok && j.TenantLabel != "" {
				return true
			}
		}
	}
	return false
}

// EvalChart evaluates one chart for a viewer.
func (s *Server) evalChart(ctx context.Context, v Viewer, id string, spec *v1alpha1.ChartSpec, ref v1alpha1.ObjectRef, style panel.Style, p evalParams, history *catalog.Catalog) *frame.Frame {
	title := spec.Title
	if title == "" && spec.Metric != nil {
		title = spec.Metric.Name
	}
	src, err := s.Registry.Source(ctx, ref)
	if err != nil {
		return errorFrame(id, title, frame.ErrConfig, err.Error(), p.Now)
	}
	cat := history
	if cat == nil {
		cat, err = src.Catalog(ctx)
	}
	if err != nil {
		return errorFrame(id, title, frame.ErrUpstream, "Discovery failed: "+err.Error(), p.Now)
	}
	step := StepForMinimum(p.Range, p.Width, src.MinStep)
	plan, err := compile.Compile(&compile.Request{
		Spec: spec, Catalog: cat, Vars: p.Vars, Scope: v.Scope, Step: step,
		Labels: func(job, metric string) map[string]bool {
			if history != nil {
				return s.historicalLabels(ctx, src, job, metric, spec, p)
			}
			return s.labelNames(ctx, src, job, metric)
		},
	})
	if err != nil {
		var ae *compile.AuthorizationError
		if errors.As(err, &ae) {
			return errorFrame(id, title, frame.ErrForbidden, err.Error(), p.Now)
		}
		return errorFrame(id, title, frame.ErrConfig, err.Error(), p.Now)
	}
	if plan.OutOfScope != "" {
		return errorFrame(id, plan.Title, frame.ErrOutOfScope, plan.OutOfScope+".", p.Now)
	}
	decorate := func(result *frame.Frame) *frame.Frame {
		if result == nil {
			return nil
		}
		result.PrometheusExternalURL = s.externalPrometheus(ref)
		result.Queries = nil
		for _, query := range plan.Queries {
			name := query.Legend
			if name == "" {
				name = plan.Title
			}
			if query.MeterPart != "" {
				name += " · " + query.MeterPart
			}
			result.Queries = append(result.Queries, frame.QueryLink{Title: name, Expr: query.Expr})
		}
		if plan.Enrich != nil {
			result.Queries = append(result.Queries, frame.QueryLink{Title: "Joined labels", Expr: plan.Enrich.Expr})
		}
		return result
	}
	// A stale frame contains enrichment and presentation as well as query
	// results. Its identity must include the entire view and access boundary.
	keyData, err := json.Marshal(struct {
		Spec     *v1alpha1.ChartSpec
		Plan     *compile.Plan
		Scope    compile.Scope
		Identity string
		Style    panel.Style
		Vars     map[string][]string
		Range    time.Duration
		Step     time.Duration
	}{spec, plan, v.Scope, v.Identity.Key(), style, p.Vars, p.Range, step})
	if err != nil {
		return decorate(errorFrame(id, title, frame.ErrConfig, err.Error(), p.Now))
	}
	cacheKey := fmt.Sprintf("%s\x00%s\x00%x", ref, id, sha256.Sum256(keyData))
	if p.Fixed {
		cacheKey += "\x00" + engine.Align(p.Now, step).Format(time.RFC3339Nano)
	}
	results := make([][]prom.Series, len(plan.Queries))
	var info []prom.Series
	var warnings []string
	var wmu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	source := ref.String()
	for i, q := range plan.Queries {
		g.Go(func() error {
			var series []prom.Series
			var w []string
			var err error
			if plan.Instant {
				series, w, err = s.Engine.Instant(gctx, source, src.Client, q.Expr, p.Now, 15*time.Second)
			} else {
				series, w, err = s.Engine.Range(gctx, source, src.Client, q.Expr, p.Range, step, plan.Window, p.Now)
			}
			logPrometheusQuery(gctx, id, source, q.Expr, plan.Instant, p.Now.Add(-p.Range), p.Now, err)
			results[i] = series
			wmu.Lock()
			warnings = append(warnings, w...)
			wmu.Unlock()
			return err
		})
	}
	if plan.Enrich != nil {
		g.Go(func() error {
			series, _, err := s.Engine.Instant(gctx, source, src.Client, plan.Enrich.Expr, p.Now, time.Minute)
			logPrometheusQuery(gctx, id, source, plan.Enrich.Expr, true, p.Now, p.Now, err)
			info = series
			return err
		})
	}
	if err := g.Wait(); err != nil {
		var le *engine.LimitError
		if errors.As(err, &le) {
			return decorate(errorFrame(id, plan.Title, frame.ErrLimit, err.Error(), p.Now))
		}
		if last := s.last.get(cacheKey); last != nil {
			stale := *last
			stale.Stale = true
			stale.Warnings = append(append([]string{}, last.Warnings...), err.Error())
			return decorate(&stale)
		}
		var pe *prom.Error
		if errors.As(err, &pe) && pe.ErrorType == "bad_data" {
			return decorate(errorFrame(id, plan.Title, frame.ErrConfig, err.Error(), p.Now))
		}
		return decorate(errorFrame(id, plan.Title, frame.ErrUpstream, err.Error(), p.Now))
	}
	var runtime panel.RuntimeMetadata
	if plan.Family != nil && !plan.Family.Activity && (plan.Family.Runtime || spec.Render == "runtime") && !plan.Age && !plan.Instant {
		var notes []string
		runtime, notes = s.runtimeMetadata(ctx, v, src, cat, results, p, step)
		warnings = append(warnings, notes...)
	}
	end := engine.Align(p.Now, step)
	fr := panel.Build(&panel.Input{
		ID: id, Spec: spec, Plan: plan, Results: results, Info: info, Runtime: runtime, Style: style,
		Job: firstJobOf(spec, cat), Start: end.Add(-p.Range), End: end, Step: step, Now: p.Now,
	})
	fr.InstanceURLs = instanceURLs(spec, cat, results)
	fr.Warnings = append(fr.Warnings, warnings...)
	fr.Scoped = !v.Scope.All && tenantScoped(spec, cat)
	decorate(fr)
	s.last.put(cacheKey, fr)
	return fr
}

func planExprs(p *compile.Plan) []string {
	var out []string
	for _, q := range p.Queries {
		out = append(out, q.Expr)
	}
	return out
}

// EvalDashboard evaluates the selected panels (all when ids is empty).
func (s *Server) EvalDashboard(ctx context.Context, v Viewer, e *Expanded, p evalParams, ids []string) map[string]*frame.Frame {
	d := e.Dashboard
	style := panel.Style{ColorBy: d.Spec.ColorBy, Colors: d.Spec.Colors}
	out := map[string]*frame.Frame{}
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	targets := e.Order
	if len(ids) > 0 {
		targets = ids
	}
	var missing []string
	for _, variable := range d.Spec.Variables {
		if variable.Required && len(p.Vars[variable.Label]) == 0 {
			t := variable.Title
			if t == "" {
				t = variable.Label
			}
			missing = append(missing, strings.ToLower(t))
		}
	}
	if len(missing) > 0 {
		for _, id := range targets {
			title := id
			if pn, ok := e.Panels[id]; ok && pn.Spec != nil && pn.Spec.Title != "" {
				title = pn.Spec.Title
			}
			out[id] = errorFrame(id, title, frame.ErrInput, "Choose a "+strings.Join(missing, " and a ")+" above.", p.Now)
		}
		return out
	}
	for _, id := range targets {
		pn, ok := e.Panels[id]
		if !ok {
			continue
		}
		g.Go(func() error {
			var fr *frame.Frame
			if pn.Error != "" || pn.Spec == nil {
				kind := pn.ErrorKind
				if kind == "" {
					kind = frame.ErrConfig
				}
				fr = errorFrame(id, id, kind, pn.Error, p.Now)
			} else {
				bound := p
				if len(pn.Bindings) > 0 {
					bound.Vars = map[string][]string{}
					for k, values := range p.Vars {
						bound.Vars[k] = values
					}
					for k, values := range pn.Bindings {
						bound.Vars[k] = values
					}
				}
				fr = s.EvalChart(gctx, v, id, pn.Spec, pn.Ref, style, bound)
			}
			mu.Lock()
			out[id] = fr
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return out
}

// Subtitle describes variables and range for exports.
func Subtitle(d *v1alpha1.ClusterDashboard, p evalParams, loc *time.Location) string {
	var parts []string
	for _, v := range d.Spec.Variables {
		if vals := p.Vars[v.Label]; len(vals) > 0 {
			parts = append(parts, v.Label+"="+strings.Join(vals, ","))
		}
	}
	parts = append(parts, "last "+humanRange(p.Range))
	parts = append(parts, "at "+p.Now.In(loc).Format("2006-01-02 15:04:05"))
	return strings.Join(parts, " · ")
}

func humanRange(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	default:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
}

// RenderModel builds the export model.
func (s *Server) RenderModel(e *Expanded, frames map[string]*frame.Frame, p evalParams) *render.Dashboard {
	d := e.Dashboard
	m := &render.Dashboard{Title: d.Spec.Title, Subtitle: Subtitle(d, p, s.Loc), Layout: e.Layout, Frames: frames,
		Fill: d.Spec.Scroll != nil && !*d.Spec.Scroll}
	if m.Title == "" {
		m.Title = d.Name
	}
	for _, f := range frames {
		if f.Stale {
			m.Stale = true
		}
	}
	return m
}

// variableValues lists choices for one dashboard variable, scoped like any
// chart query.
func (s *Server) variableValues(ctx context.Context, v Viewer, e *Expanded, variable v1alpha1.Variable, p evalParams) ([]string, error) {
	if len(variable.Values) > 0 {
		return variable.Values, nil
	}
	ref, err := s.promRef(nil, v1alpha1.SourceReference(e.Dashboard.Spec.PrometheusRef, e.Dashboard.Spec.DataSourceRef))
	if err != nil {
		return nil, err
	}
	src, err := s.Registry.Source(ctx, ref)
	if err != nil {
		return nil, err
	}
	cat, err := src.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	if ext, ok := cat.ExternalLabels[variable.Label]; ok {
		return []string{ext}, nil
	}
	var families []v1alpha1.FamilyRef
	if variable.Source != nil {
		families = append(families, *variable.Source)
	} else {
		seen := map[string]bool{}
		for _, id := range e.Order {
			pn := e.Panels[id]
			if pn.Spec == nil || pn.Ref != ref {
				continue
			}
			for _, f := range pn.Spec.Families() {
				if !seen[f.String()] {
					seen[f.String()] = true
					families = append(families, f)
				}
			}
		}
		for _, repeat := range e.Repeats {
			if source := repeat.Item.Repeat.Source; source != nil {
				if !seen[source.String()] {
					seen[source.String()] = true
					families = append(families, *source)
				}
			}
			for _, id := range repeat.Expanded.Order {
				pn := repeat.Expanded.Panels[id]
				if pn.Spec == nil || pn.Ref != ref {
					continue
				}
				for _, f := range pn.Spec.Families() {
					if !seen[f.String()] {
						seen[f.String()] = true
						families = append(families, f)
					}
				}
			}
		}
	}
	// Other variables narrow the choices, except the one being listed.
	others := map[string][]string{}
	for k, vals := range p.Vars {
		if k != variable.Label {
			others[k] = vals
		}
	}
	var selectors []string
	var resolved []v1alpha1.FamilyRef
	for _, source := range families {
		resolved = append(resolved, cat.FamilyRefs(source.Job, source.Name)...)
	}
	for _, f := range resolved {
		fam, ok := cat.Family(f.Job, f.Name)
		if !ok {
			continue
		}
		metric := fam.Metric()
		if fam.Kind == catalog.KindHeatmap && fam.Encoding == "classic" {
			metric += "_bucket"
		}
		names := s.labelNames(ctx, src, f.Job, metric)
		if names != nil && !names[variable.Label] {
			continue
		}
		sel, err := compile.Selector(&compile.Request{
			Catalog: cat, Vars: others, Scope: v.Scope,
			Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) },
		}, f.Job, f.Name)
		if err == nil {
			selectors = append(selectors, sel)
		}
	}
	if len(selectors) == 0 {
		return nil, nil
	}
	values, err := src.Client.LabelValues(ctx, variable.Label, selectors, p.Now.Add(-p.Range), p.Now)
	if err != nil {
		return nil, err
	}
	sortLabelValues(values)
	if len(values) > 500 {
		values = values[:500]
	}
	return values, nil
}

// ResolveVars validates variable values against the dashboard.
func ResolveVars(d *v1alpha1.ClusterDashboard, raw map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	declared := map[string]v1alpha1.Variable{}
	for _, v := range d.Spec.Variables {
		declared[v.Label] = v
	}
	for label, values := range raw {
		v, ok := declared[label]
		if !ok {
			return nil, fmt.Errorf("variable %q is not declared by this dashboard", label)
		}
		var clean []string
		for _, val := range values {
			if val == "" {
				continue
			}
			if len(v.Values) > 0 && !slices.Contains(v.Values, val) {
				return nil, fmt.Errorf("%q is not an allowed value of %s", val, label)
			}
			clean = append(clean, val)
		}
		if len(clean) > 1 && !v.Multi {
			return nil, fmt.Errorf("variable %s takes one value", label)
		}
		if len(clean) > 64 {
			return nil, fmt.Errorf("too many values for %s", label)
		}
		out[label] = clean
	}
	for _, v := range d.Spec.Variables {
		if len(out[v.Label]) == 0 && len(v.Default) > 0 {
			out[v.Label] = v.Default
		}
	}
	return out, nil
}

// ChartVars accepts any label for standalone charts: variables only narrow.
func ChartVars(raw map[string][]string) (map[string][]string, error) {
	if len(raw) > 8 {
		return nil, errors.New("too many variables")
	}
	out := map[string][]string{}
	for label, values := range raw {
		if !labelNameRe.MatchString(label) || label == "job" || label == "__name__" {
			return nil, fmt.Errorf("invalid variable %q", label)
		}
		var clean []string
		for _, v := range values {
			if v != "" {
				clean = append(clean, v)
			}
		}
		out[label] = clean
	}
	return out, nil
}

// viewerFor computes scope for an identity.
func (s *Server) viewerFor(ctx context.Context, id *auth.Identity) (Viewer, error) {
	scope, err := s.Authz.Scope(ctx, id)
	if err != nil {
		return Viewer{}, err
	}
	return Viewer{Identity: id, Scope: scope}, nil
}

// firstJobOf returns the catalog entry of the chart's first family. An omitted
// job resolves only when exactly one job has the family.
func firstJobOf(spec *v1alpha1.ChartSpec, cat *catalog.Catalog) *catalog.Job {
	if f := spec.Families(); len(f) > 0 {
		if refs := cat.FamilyRefs(f[0].Job, f[0].Name); len(refs) == 1 {
			return cat.Jobs[refs[0].Job]
		}
	}
	return nil
}
