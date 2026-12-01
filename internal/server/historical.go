package server

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

func (s *Server) EvalChart(ctx context.Context, v Viewer, id string, spec *v1alpha1.ChartSpec, ref v1alpha1.ObjectRef, style panel.Style, p evalParams) *frame.Frame {
	if spec.NoData == nil {
		return s.evalChart(ctx, v, id, spec, ref, style, p, nil)
	}
	if err := spec.Validate(); err != nil {
		return errorFrame(id, spec.Title, frame.ErrConfig, err.Error(), p.Now)
	}
	lookback, _ := spec.NoData.Lookback()
	if s.MaxRange > 0 && lookback > s.MaxRange {
		lookback = s.MaxRange
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	info := &frame.NoData{SelectedStart: p.Now.Add(-p.Range).UnixMilli(), SelectedEnd: p.Now.UnixMilli(), MaxLookback: lookback.Milliseconds()}
	empty := func() *frame.Frame {
		info.Message = "No matching chart data found within " + humanRange(lookback) + " before the selected end time."
		return &frame.Frame{ID: id, Title: spec.Title, Kind: catalog.KindLine, Start: info.SelectedStart, End: info.SelectedEnd, EvaluatedAt: p.Now.UnixMilli(), NoMatch: true, NoData: info}
	}
	src, err := s.Registry.Source(ctx, ref)
	if err != nil {
		return errorFrame(id, spec.Title, frame.ErrConfig, err.Error(), p.Now)
	}
	cat, err := src.Catalog(ctx)
	if err != nil {
		return errorFrame(id, spec.Title, frame.ErrUpstream, "Discovery failed: "+err.Error(), p.Now)
	}
	cat, missing, err := s.historicalCatalog(ctx, v, src, cat, spec, p, lookback)
	if err != nil {
		return historyError(id, spec.Title, err, p.Now)
	}
	if missing {
		return empty()
	}
	current := s.evalChart(ctx, v, id, spec, ref, style, p, cat)
	if current.Error != nil || current.Stale || frameHasData(current) {
		return current
	}
	step := StepFor(p.Range, p.Width)
	plan, err := compile.Compile(&compile.Request{Spec: spec, Catalog: cat, Vars: p.Vars, Scope: v.Scope, Step: step, Labels: func(job, metric string) map[string]bool { return s.historicalLabels(ctx, src, job, metric, spec, p) }})
	if err != nil {
		return historyError(id, spec.Title, err, p.Now)
	}
	latest, err := s.latestSample(ctx, src, cat, v.Scope, plan, p.Now, lookback)
	if err != nil {
		return historyError(id, spec.Title, err, p.Now)
	}
	if latest.IsZero() {
		return empty()
	}
	info.LastAvailable = latest.UnixMilli()
	historical := p
	// Include the actual final scrape in a step-aligned range without inventing
	// a sample at the current time. Engine.Instant retains the exact timestamp.
	historical.Now = latest
	if !plan.Instant && !engine.Align(latest, step).Equal(latest) {
		historical.Now = engine.Align(latest, step).Add(step)
	}
	historical.Fixed = true
	result := s.evalChart(ctx, v, id, spec, ref, style, historical, cat)
	if result.Error != nil || result.Stale {
		return result
	}
	if !frameHasData(result) {
		return empty()
	}
	info.Historical = true
	result.NoData = info
	result.EvaluatedAt = p.Now.UnixMilli()
	return result
}

func historyError(id, title string, err error, now time.Time) *frame.Frame {
	kind := frame.ErrUpstream
	switch err.(type) {
	case *compile.AuthorizationError:
		kind = frame.ErrForbidden
	case *engine.LimitError:
		kind = frame.ErrLimit
	}
	return errorFrame(id, title, kind, "Historical lookup: "+err.Error(), now)
}

func frameHasData(f *frame.Frame) bool {
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	for _, line := range f.Lines {
		for _, point := range line.Points {
			if finite(point.V) {
				return true
			}
		}
	}
	if f.Heatmap != nil {
		for _, row := range f.Heatmap.Rates {
			for _, value := range row {
				if finite(value) {
					return true
				}
			}
		}
	}
	if f.States != nil && len(f.States.Rows) > 0 {
		return true
	}
	if f.Table != nil && len(f.Table.Rows) > 0 {
		return true
	}
	return f.Meters != nil && len(f.Meters.Rows) > 0
}

// historicalSelector discovers only explicitly declared families and preserves
// selected labels, chart matches and the caller's namespace restriction.
func historicalSelector(cat *catalog.Catalog, scope compile.Scope, job, name string, match map[string]v1alpha1.Matcher, vars map[string][]string) (string, error) {
	if job == "*" {
		return "", fmt.Errorf("historical lookup requires an exact job")
	}
	parts := []string{labels.MustNewMatcher(labels.MatchEqual, "job", job).String(), labels.MustNewMatcher(labels.MatchRegexp, "__name__", regexp.QuoteMeta(name)+"(_bucket|_sum|_count|_created)?").String()}
	tenant := cat.NamespaceLabel
	if j := cat.Jobs[job]; j != nil {
		if j.TenancyUnknown && !scope.All {
			return "", &compile.AuthorizationError{Msg: "namespace scoping is unavailable"}
		}
		if j.TenantLabel != "" {
			tenant = j.TenantLabel
		}
	}
	if !scope.All {
		if tenant == "" || !labelNameRe.MatchString(tenant) {
			return "", &compile.AuthorizationError{Msg: "historical namespace scoping is unavailable"}
		}
		if scope.Strict && len(scope.Namespaces) == 0 {
			return "", &compile.AuthorizationError{Msg: "this link has no namespaces"}
		}
		parts = append(parts, labels.MustNewMatcher(labels.MatchRegexp, tenant, scope.Matcher()).String())
	}
	for _, key := range v1alpha1.SortedKeys(vars) {
		values := vars[key]
		if len(values) == 0 {
			continue
		}
		if _, external := cat.ExternalLabels[key]; external {
			continue
		}
		if !labelNameRe.MatchString(key) {
			return "", fmt.Errorf("invalid filter label %q", key)
		}
		escaped := make([]string, len(values))
		for i, value := range values {
			escaped[i] = regexp.QuoteMeta(value)
		}
		parts = append(parts, labels.MustNewMatcher(labels.MatchRegexp, key, strings.Join(escaped, "|")).String())
	}
	for _, key := range v1alpha1.SortedKeys(match) {
		if !labelNameRe.MatchString(key) {
			return "", fmt.Errorf("invalid chart match label %q", key)
		}
		m := match[key]
		typ := labels.MatchEqual
		value := ""
		switch {
		case m.Eq != nil:
			value = *m.Eq
		case m.Ne != nil:
			typ = labels.MatchNotEqual
			value = *m.Ne
		case m.Re != nil:
			typ = labels.MatchRegexp
			value = *m.Re
		case m.Nre != nil:
			typ = labels.MatchNotRegexp
			value = *m.Nre
		case m.In != nil || m.NotIn != nil:
			typ = labels.MatchRegexp
			values := m.In
			if m.NotIn != nil {
				typ = labels.MatchNotRegexp
				values = m.NotIn
			}
			escaped := make([]string, len(values))
			for i, value := range values {
				escaped[i] = regexp.QuoteMeta(value)
			}
			value = strings.Join(escaped, "|")
		default:
			return "", fmt.Errorf("invalid chart matcher")
		}
		matcher, err := labels.NewMatcher(typ, key, value)
		if err != nil {
			return "", err
		}
		parts = append(parts, matcher.String())
	}
	return "{" + strings.Join(parts, ",") + "}", nil
}

func (s *Server) historicalCatalog(ctx context.Context, v Viewer, src *catalog.Source, base *catalog.Catalog, spec *v1alpha1.ChartSpec, p evalParams, lookback time.Duration) (*catalog.Catalog, bool, error) {
	cat := *base
	cat.Jobs = maps.Clone(base.Jobs)
	cat.Families = maps.Clone(base.Families)
	var metadata map[string][]prom.Metadata
	missing := false
	required := *spec
	required.Series = nil
	required.Enrich = nil
	required.Where = nil
	for _, source := range spec.Series {
		if !source.Optional {
			required.Series = append(required.Series, source)
		}
	}
	requiredRefs := map[string]bool{}
	for _, source := range required.Families() {
		requiredRefs[source.String()] = true
	}
	declared := map[string]string{}
	for _, ref := range spec.Families() {
		if ref.Type != "" && declared[ref.String()] == "" {
			declared[ref.String()] = ref.Type
		}
	}
	for _, ref := range spec.Families() {
		if _, ok := cat.Family(ref.Job, ref.Name); ok {
			continue
		}
		selector, err := historicalSelector(&cat, v.Scope, ref.Job, ref.Name, spec.Match, p.Vars)
		if err != nil {
			return nil, false, err
		}
		bound := p
		bound.Range = lookback
		names, err := s.discoveredValues(ctx, src, "__name__", []string{selector}, bound)
		if err != nil {
			return nil, false, err
		}
		if len(names) == 0 {
			missing = missing || requiredRefs[ref.String()]
			continue
		}
		if len(names) > 16 {
			return nil, false, &engine.LimitError{Msg: "historical family discovery exceeded 16 metric names"}
		}
		if metadata == nil {
			metadata, err = src.Client.Metadata(ctx)
			if err != nil {
				return nil, false, err
			}
		}
		set := map[string]bool{}
		for _, name := range names {
			set[name] = true
		}
		family := catalog.Infer(ref.Job, ref.Name, set, metadata)
		if family.Kind == catalog.KindUnsupported && len(metadata[ref.Name]) == 0 {
			// Prometheus serves metadata only for families its active targets
			// expose, so an exporter that is offline (or stopped exposing the
			// family) leaves untyped names without any. The chart's declared
			// type stands in for the missing metadata.
			declareType(family, declared[ref.String()])
		}
		families := maps.Clone(cat.Families[ref.Job])
		if families == nil {
			families = map[string]*catalog.Family{}
		}
		families[ref.Name] = family
		cat.Families[ref.Job] = families
		if cat.Jobs[ref.Job] == nil {
			cat.Jobs[ref.Job] = &catalog.Job{Name: ref.Job, TenantLabel: cat.NamespaceLabel}
		}
	}
	return &cat, missing, nil
}

func (s *Server) historicalLabels(ctx context.Context, src *catalog.Source, job, metric string, spec *v1alpha1.ChartSpec, p evalParams) map[string]bool {
	lookback, _ := spec.NoData.Lookback()
	selector := metric + "{" + labels.MustNewMatcher(labels.MatchEqual, "job", job).String() + "}"
	key := src.Ref.String() + "\x00history\x00" + selector + "\x00" + lookback.String()
	s.labelsMu.Lock()
	entry, ok := s.labels[key]
	s.labelsMu.Unlock()
	if ok && time.Since(entry.at) < time.Minute {
		return withSelectedLabels(entry.names, p.Vars)
	}
	names, err := src.Client.LabelNames(ctx, []string{selector}, p.Now.Add(-lookback), p.Now)
	if err != nil {
		return nil
	}
	found := map[string]bool{}
	for _, name := range names {
		found[name] = true
	}
	s.labelsMu.Lock()
	if s.labels == nil {
		s.labels = map[string]labelEntry{}
	}
	s.labels[key] = labelEntry{names: found, at: time.Now()}
	s.labelsMu.Unlock()
	return withSelectedLabels(found, p.Vars)
}

func withSelectedLabels(present map[string]bool, vars map[string][]string) map[string]bool {
	result := maps.Clone(present)
	if result == nil {
		result = map[string]bool{}
	}
	// A missing selected label must narrow to no data, never silently broaden
	// a historical lookup to a different model, task or namespace.
	for label, values := range vars {
		if len(values) > 0 {
			result[label] = true
		}
	}
	return result
}

// latestSample finds the latest finite chart-query output, rather than the
// latest scrape of a counter that may have stopped changing hours earlier.
// Small recent windows are searched first; older windows double in size.
func (s *Server) latestSample(ctx context.Context, src *catalog.Source, cat *catalog.Catalog, scope compile.Scope, plan *compile.Plan, end time.Time, lookback time.Duration) (time.Time, error) {
	if len(plan.Queries) > 16 {
		return time.Time{}, &engine.LimitError{Msg: "historical lookup exceeded 16 chart queries"}
	}
	if len(plan.Queries) == 0 {
		return time.Time{}, nil
	}
	step := 15 * time.Second
	expressions := make([]string, 0, len(plan.Queries))
	for _, q := range plan.Queries {
		ast, err := parser.NewParser(parser.Options{}).ParseExpr(q.Expr)
		if err != nil {
			return time.Time{}, err
		}
		var failure error
		parser.Inspect(ast, func(n parser.Node, _ []parser.Node) error {
			if vs, ok := n.(*parser.VectorSelector); ok && (vs.OriginalOffset != 0 || vs.Timestamp != nil || vs.StartOrEnd != 0) {
				failure = fmt.Errorf("historical lookup does not support offset or @ selectors")
				return failure
			}
			return nil
		})
		if failure != nil {
			return time.Time{}, failure
		}
		expression := "((" + q.Expr + ") > -Inf) < +Inf"
		if plan.Family != nil && plan.Family.Encoding == "native" {
			expression = q.Expr
		}
		expressions = append(expressions, "("+expression+")")
	}
	sort.Strings(expressions)
	query := func(expr string, at time.Time) ([]prom.Series, error) {
		if err := compile.Check(expr, cat, scope); err != nil {
			return nil, err
		}
		result, warnings, err := s.Engine.Instant(ctx, src.Ref.String(), src.Client, expr, at, time.Millisecond)
		if err == nil && len(warnings) > 0 {
			return nil, fmt.Errorf("incomplete historical query: %s", strings.Join(warnings, "; "))
		}
		return result, err
	}
	subquery := func(expression string, from, to time.Time) string {
		return expression + fmt.Sprintf("[%dms:%dms]", to.Sub(from).Milliseconds(), step.Milliseconds())
	}
	present := func(from, to time.Time) (bool, error) {
		terms := make([]string, len(expressions))
		for i, expression := range expressions {
			terms[i] = "present_over_time(" + subquery(expression, from, to) + ")"
		}
		rows, err := query("max("+strings.Join(terms, " or ")+")", to)
		for _, row := range rows {
			for _, point := range row.Points {
				if point.V == 1 {
					return true, err
				}
			}
		}
		return false, err
	}
	floor := engine.Align(end, step).Add(-lookback)
	right := engine.Align(end, step)
	span := 15 * time.Minute
	var left time.Time
	for {
		left = right.Add(-span)
		if left.Before(floor) {
			left = floor
		}
		found, err := present(left, right)
		if err != nil {
			return time.Time{}, err
		}
		if found {
			break
		}
		if !left.After(floor) {
			return time.Time{}, nil
		}
		right = left
		span *= 2
	}
	for right.Sub(left) > step {
		middle := time.UnixMilli(left.UnixMilli() + right.Sub(left).Milliseconds()/2)
		found, err := present(middle, right)
		if err != nil {
			return time.Time{}, err
		}
		if found {
			left = middle
		} else {
			right = middle
		}
	}
	var latest int64
	for _, expression := range expressions {
		rows, err := query(subquery(expression, left, right), right)
		if err != nil {
			return time.Time{}, err
		}
		points := 0
		for _, row := range rows {
			points += len(row.Points) + len(row.Histograms)
			if points > 50000 {
				return time.Time{}, &engine.LimitError{Msg: "historical refinement exceeded 50000 samples"}
			}
			for _, point := range row.Points {
				if !math.IsNaN(point.V) && !math.IsInf(point.V, 0) && point.T > latest {
					latest = point.T
				}
			}
			for _, point := range row.Histograms {
				if point.T > latest {
					latest = point.T
				}
			}
		}
	}
	if latest == 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(latest), nil
}

// declareType types a retained family from the chart's declaration when
// Prometheus has no metadata for it. Only types that need no further
// structure are accepted: heatmaps need buckets and states a decoder.
func declareType(f *catalog.Family, kind string) {
	switch kind {
	case catalog.KindLine, catalog.KindRate, catalog.KindInfo:
		f.Kind, f.Reason, f.Basis = kind, "", "declared type; no Prometheus metadata for retained series"
	}
}
