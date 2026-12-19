package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/layout"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/render"
	"golang.org/x/sync/errgroup"
)

// The explorer renders any discovered family. Unlike dashboards, which
// decide what they expose, it requires get on every monitor that scrapes
// the job; tenant scoping applies on top.

// jobReadable reports whether the identity may explore a job.
func (s *Server) jobReadable(ctx context.Context, id *auth.Identity, j *catalog.Job) bool {
	if id.ReadAll {
		return true
	}
	if j.SourceRef != nil {
		return s.sourceReadable(ctx, id, *j.SourceRef)
	}
	if len(j.Monitors) == 0 {
		return false // never attributed to a monitor
	}
	for _, m := range j.Monitors {
		if !s.monitorReadable(ctx, id, m) {
			return false
		}
	}
	return true
}

// listPrometheus lists Prometheus resources referenced by the configuration.
func (s *Server) listPrometheus(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	seen := map[string]v1alpha1.ObjectRef{}
	if s.DefaultPrometheus != nil {
		seen[s.DefaultPrometheus.String()] = *s.DefaultPrometheus
	}
	for _, d := range s.Store.Dashboards() {
		if ref := v1alpha1.SourceReference(d.Spec.PrometheusRef, d.Spec.DataSourceRef); ref != nil {
			seen[ref.String()] = *ref
		}
	}
	if s.Registry.DataSources != nil {
		for _, d := range s.Registry.DataSources.DataSources() {
			ref := v1alpha1.ObjectRef{Kind: d.Kind, Namespace: d.Namespace, Name: d.Name}
			if s.sourceReadable(r.Context(), id, ref) {
				seen[ref.String()] = ref
			}
		}
	}
	out := []v1alpha1.ObjectRef{}
	for _, k := range v1alpha1.SortedKeys(seen) {
		out = append(out, seen[k])
	}
	def := ""
	if s.DefaultPrometheus != nil {
		def = s.DefaultPrometheus.SourcePath()
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out, "default": def}, "private, no-store")
}

type exploreTarget struct {
	id     *auth.Identity
	viewer Viewer
	ref    v1alpha1.ObjectRef
	src    *catalog.Source
	cat    *catalog.Catalog
	job    *catalog.Job
}

func (s *Server) exploreTarget(w http.ResponseWriter, r *http.Request) (*exploreTarget, bool) {
	id, ok := s.identify(w, r)
	if !ok {
		return nil, false
	}
	t := &exploreTarget{id: id, ref: sourcePathRef(r)}
	if t.ref.SourceKind() != "Prometheus" && !s.sourceReadable(r.Context(), id, t.ref) {
		writeError(w, http.StatusForbidden, frame.ErrForbidden, "source unavailable")
		return nil, false
	}
	var err error
	if t.src, err = s.Registry.Source(r.Context(), t.ref); err != nil {
		writeError(w, http.StatusNotFound, "notfound", err.Error())
		return nil, false
	}
	if t.cat, err = t.src.Catalog(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, frame.ErrUpstream, err.Error())
		return nil, false
	}
	jobName := r.URL.Query().Get("job")
	t.job = t.cat.Jobs[jobName]
	if t.job == nil || !s.jobReadable(r.Context(), id, t.job) {
		// Unknown and unreadable jobs are indistinguishable.
		writeError(w, http.StatusForbidden, frame.ErrForbidden, fmt.Sprintf("You may not explore job %q: get on its monitors is required.", jobName))
		return nil, false
	}
	if t.viewer, err = s.viewerFor(r.Context(), id); err != nil {
		s.authorizeErr(w, err)
		return nil, false
	}
	if t.src.IsArchive() {
		p := evalParams{Dataset: r.URL.Query().Get("dataset"), Now: time.Now(), Range: time.Hour}
		cat, _, err := archiveSelection(t.src, t.cat, t.viewer.Scope, p)
		if err != nil {
			writeError(w, http.StatusForbidden, frame.ErrForbidden, err.Error())
			return nil, false
		}
		t.cat = cat
	}
	return t, true
}

// exploreChart renders one family with optional filters (var-*),
// aggregation (agg=sum&by=node,mode) and top=N.
func (s *Server) exploreChart(w http.ResponseWriter, r *http.Request) {
	t, ok := s.exploreTarget(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	name := q.Get("family")
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: t.job.Name, Name: name}, View: q.Get("view"), Render: q.Get("render")}
	if spec.Render == "map" || spec.Render == "map3d" {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, "maps require a Chart CRD with explicit geo coordinate metrics; individual metrics cannot render as maps")
		return
	}
	spec.TimeAxis = q.Get("time-axis")
	if spec.Render == "duration" {
		raw := q.Get("duration-values")
		if raw == "" {
			raw = "1"
		}
		spec.Duration = &v1alpha1.Duration{}
		for _, text := range strings.Split(raw, ",") {
			text = strings.TrimSpace(text)
			value, err := strconv.ParseFloat(text, 64)
			if err != nil {
				writeError(w, http.StatusBadRequest, frame.ErrConfig, "invalid duration value")
				return
			}
			spec.Duration.Values = append(spec.Duration.Values, v1alpha1.DurationValue{Value: value, Label: text})
		}
	}
	if raw := q.Get("quantile"); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, frame.ErrConfig, "invalid quantile")
			return
		}
		spec.Quantile = &value
	}
	if op := q.Get("agg"); op != "" {
		spec.Aggregate = &v1alpha1.Aggregate{Op: op}
		for _, l := range strings.Split(q.Get("by"), ",") {
			if l = strings.TrimSpace(l); l != "" {
				spec.Aggregate.By = append(spec.Aggregate.By, l)
			}
		}
	}
	if n, err := strconv.Atoi(q.Get("top")); err == nil && n > 0 {
		spec.Top = &v1alpha1.Top{Count: n, At: "end"}
	}
	if f, ok := t.cat.Family(t.job.Name, name); ok && f.Title != "" {
		spec.Title = f.Title
	}
	width := floatParam(r, "w", 640, 160, 3840)
	height := floatParam(r, "h", layout.DefaultHeight, 120, 2160)
	p, err := s.params(r, nil, width)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	opts := s.options(r)
	opts.HideHeader = q.Get("header") == "0"
	prefix := fmt.Sprintf("x%x", sha256.Sum256([]byte(t.ref.String()+"\x00"+t.job.Name+"\x00"+name)))
	evaluate := func(ctx context.Context, bound evalParams, id, title string) panelResponse {
		fr := s.EvalChart(ctx, t.viewer, id, spec, t.ref, panel.Style{}, bound)
		if fr.Title == "" {
			fr.Title = name
		}
		if title != "" {
			fr.Title = title
		}
		var queries []string
		if fr.Geo != nil {
			for _, q := range fr.Queries {
				queries = append(queries, q.Expr)
			}
		}
		if plan, err := compile.Compile(&compile.Request{Spec: spec, Catalog: t.cat, Vars: bound.Vars, Scope: t.viewer.Scope, Step: StepForMinimum(bound.Range, width, t.src.MinStep), Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, t.src, job, metric) }}); err == nil && fr.Geo == nil {
			queries = planExprs(plan)
		}
		svg, geom := render.FrameSVG(fr, width, height, opts, id)
		return panelResponse{ID: id, SVG: string(svg), Geometry: geom, Frame: fr, Queries: queries, QueryTokens: highlightQueries(queries)}
	}
	if split := q.Get("split"); split != "" {
		if !labelNameRe.MatchString(split) || split == "job" || split == "__name__" || split == "le" {
			writeError(w, http.StatusBadRequest, frame.ErrConfig, "split must name a series label other than job, __name__ or le")
			return
		}
		selector, err := compile.Selector(&compile.Request{Spec: spec, Catalog: t.cat, Vars: p.Vars, Scope: t.viewer.Scope,
			Labels: func(job, metric string) map[string]bool { return s.labelNames(r.Context(), t.src, job, metric) },
		}, t.job.Name, name)
		if err != nil {
			writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
			return
		}
		values, err := s.discoveredValues(r.Context(), t.src, split, []string{selector}, p)
		if err != nil {
			writeError(w, http.StatusBadGateway, frame.ErrUpstream, err.Error())
			return
		}
		if selected := p.Vars[split]; len(selected) > 0 {
			var filtered []string
			for _, value := range values {
				for _, wanted := range selected {
					if value == wanted {
						filtered = append(filtered, value)
						break
					}
				}
			}
			values = filtered
		}
		sort.Slice(values, func(i, j int) bool { return naturalLess(values[i], values[j]) })
		const maxGroups = 24
		groups := make([]panelResponse, min(maxGroups, len(values)))
		g, ctx := errgroup.WithContext(r.Context())
		g.SetLimit(4)
		for i := range groups {
			g.Go(func() error {
				bound := p
				bound.Vars = make(map[string][]string, len(p.Vars)+1)
				for label, values := range p.Vars {
					bound.Vars[label] = values
				}
				bound.Vars[split] = []string{values[i]}
				groups[i] = evaluate(ctx, bound, fmt.Sprintf("%sg%d", prefix, i), split+"="+values[i])
				return nil
			})
		}
		_ = g.Wait()
		if len(groups) == 0 {
			fr := errorFrame(name, spec.Title, frame.ErrInput, "No split values match this time range and selection.", p.Now)
			svg, geom := render.FrameSVG(fr, width, height, opts, prefix)
			writeJSON(w, http.StatusOK, panelResponse{ID: name, SVG: string(svg), Geometry: geom, Frame: fr}, "private, no-store")
			return
		}
		result := groups[0]
		result.Groups, result.MoreGroups = groups, max(0, len(values)-maxGroups)
		writeJSON(w, http.StatusOK, result, "private, no-store")
		return
	}
	writeJSON(w, http.StatusOK, evaluate(r.Context(), p, prefix, ""), "private, no-store")
}

// exploreLabels lists label names and values of a job (or one family) under
// the viewer's scope, for explorer filters.
func (s *Server) exploreLabels(w http.ResponseWriter, r *http.Request) {
	t, ok := s.exploreTarget(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var sel string
	var err error
	vars, verr := ChartVars(varsFrom(r))
	if verr != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, verr.Error())
		return
	}
	req := &compile.Request{Catalog: t.cat, Scope: t.viewer.Scope, Vars: vars}
	if family := q.Get("family"); family != "" {
		sel, err = compile.Selector(req, t.job.Name, family)
	} else {
		sel, err = compile.JobSelector(t.cat, t.viewer.Scope, t.job.Name)
	}
	if err != nil {
		var ae *compile.AuthorizationError
		status := http.StatusBadRequest
		if errors.As(err, &ae) {
			status = http.StatusForbidden
		}
		writeError(w, status, frame.ErrConfig, err.Error())
		return
	}
	window, err := s.params(r, nil, 800)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	now, start := window.Now, window.Now.Add(-window.Range)
	names, err := t.src.Client.LabelNames(r.Context(), []string{sel}, start, now)
	if err != nil {
		writeError(w, http.StatusBadGateway, frame.ErrUpstream, err.Error())
		return
	}
	skip := map[string]bool{"__name__": true, "job": true, "endpoint": true, "service": true, "metrics_path": true, "prometheus": true, "id": true, "image_id": true, "uid": true}
	type labelOut struct {
		Name   string   `json:"name"`
		Values []string `json:"values"`
		More   bool     `json:"more,omitempty"`
	}
	out := []labelOut{}
	sort.Slice(names, func(i, j int) bool {
		ri, rj := labelRank(names[i]), labelRank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	// instance duplicates node or pod when the two map one-to-one; offer
	// the readable label only.
	present := map[string]bool{}
	for _, n := range names {
		present[n] = true
	}
	if present["instance"] {
		for _, entity := range []string{"node", "pod"} {
			if present[entity] && s.oneToOne(r.Context(), t, sel, "instance", entity) {
				skip["instance"] = true
				break
			}
		}
	}
	jobLevel := q.Get("family") == ""
	for _, n := range names {
		if skip[n] || len(out) >= 16 {
			continue
		}
		// Across a whole job only entity labels make useful filters.
		if jobLevel && labelRank(n) == len(labelOrder) && !t.src.IsArchive() {
			continue
		}
		valueSelector := sel
		if family := q.Get("family"); family != "" && len(vars[n]) > 0 {
			others := map[string][]string{}
			for label, values := range vars {
				if label != n {
					others[label] = values
				}
			}
			valueSelector, err = compile.Selector(&compile.Request{Catalog: t.cat, Scope: t.viewer.Scope, Vars: others}, t.job.Name, family)
			if err != nil {
				continue
			}
		}
		values, err := t.src.Client.LabelValues(r.Context(), n, []string{valueSelector}, start, now)
		if err != nil || len(values) == 0 || len(values) < 2 && len(vars[n]) == 0 && !t.src.IsArchive() {
			continue // a single value filters nothing
		}
		sortLabelValues(values)
		l := labelOut{Name: n, Values: values}
		if len(values) > 300 {
			l.Values, l.More = values[:300], true
		}
		out = append(out, l)
	}
	writeJSON(w, http.StatusOK, map[string]any{"selector": sel, "labels": out}, "private, no-store")
}

var labelOrder = []string{"source_directory", "node", "instance", "namespace", "pod", "container", "device", "mountpoint", "interface", "mode", "cpu"}

func labelRank(l string) int {
	for i, p := range labelOrder {
		if p == l {
			return i
		}
	}
	return len(labelOrder)
}

func varsFrom(r *http.Request) map[string][]string {
	raw := map[string][]string{}
	for k, vs := range r.URL.Query() {
		if label, ok := strings.CutPrefix(k, "var-"); ok {
			raw[label] = vs
		}
	}
	return raw
}

// oneToOne checks on live series whether labels a and b are a bijection.
func (s *Server) oneToOne(ctx context.Context, t *exploreTarget, sel, a, b string) bool {
	series, _, err := t.src.Client.Query(ctx, fmt.Sprintf("group by (%s, %s) (%s)", a, b, sel), time.Now())
	if err != nil || len(series) == 0 {
		return false
	}
	ab, ba := map[string]string{}, map[string]string{}
	for _, x := range series {
		va, vb := x.Labels[a], x.Labels[b]
		if va == "" || vb == "" {
			return false
		}
		if p, ok := ab[va]; ok && p != vb {
			return false
		}
		if p, ok := ba[vb]; ok && p != va {
			return false
		}
		ab[va], ba[vb] = vb, va
	}
	return true
}

func (s *Server) sourceReadable(ctx context.Context, id *auth.Identity, ref v1alpha1.ObjectRef) bool {
	if id.ReadAll {
		return true
	}
	resource := v1alpha1.ResourceDataSources
	if ref.SourceKind() == v1alpha1.KindClusterDataSource {
		resource = v1alpha1.ResourceClusterDataSources
	}
	allowed, err := s.Authz.Allowed(ctx, id, authz.Attributes{Group: v1alpha1.Group, Resource: resource, Namespace: ref.Namespace, Name: ref.Name, Verb: "get"})
	return err == nil && allowed
}
func sourcePathRef(r *http.Request) v1alpha1.ObjectRef {
	ref := v1alpha1.ObjectRef{Kind: r.PathValue("kind"), Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if ref.Kind == v1alpha1.KindClusterDataSource {
		ref.Namespace = ""
	}
	if ref.Kind == "Prometheus" {
		ref.Kind = ""
	}
	return ref
}
