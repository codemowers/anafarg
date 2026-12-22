// Package compile turns typed chart specs into PromQL query plans. Every
// selector carries an exact job matcher and, for tenant-scoped jobs, the
// viewer's namespace matcher; Check enforces both on the parsed expression.
package compile

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/presentation"
	"github.com/codemowers/anafarg/internal/units"
)

// Scope is the viewer's tenant scope.
type Scope struct {
	// All disables tenant filtering (oidc/anonymous modes, or cluster-wide
	// list pods).
	All bool
	// Namespaces the viewer may list Pods in, sorted.
	Namespaces []string
	// Strict excludes series without a namespace label (node and cluster
	// series), and forbids charts reading a family that has none. Dashboard
	// links use it; logged-in viewers do not.
	Strict bool
}

// Key identifies the scope for cache sharing.
func (s Scope) Key() string {
	switch {
	case s.All:
		return "*"
	case s.Strict:
		return "=" + strings.Join(s.Namespaces, ",")
	}
	return strings.Join(s.Namespaces, ",")
}

// Matcher returns the tenant regex value: one of the namespaces and, unless
// strict, the empty value of cluster-scoped series.
func (s Scope) Matcher() string {
	var parts []string
	if !s.Strict {
		parts = append(parts, "")
	}
	for _, ns := range s.Namespaces {
		parts = append(parts, regexp.QuoteMeta(ns))
	}
	return strings.Join(parts, "|")
}

// tenantLabel is the label scoping job j, or empty when j is unscoped. A
// strict scope always scopes, falling back to the catalog's namespace label
// (or namespace) when discovery has no tenancy information.
func (s Scope) tenantLabel(cat *catalog.Catalog, j *catalog.Job) string {
	switch {
	case j.TenantLabel != "":
		return j.TenantLabel
	case !s.Strict:
		return ""
	case cat.NamespaceLabel != "":
		return cat.NamespaceLabel
	}
	return "namespace"
}

// Labels lists label names present on a family's series, or nil if unknown.
type Labels func(job, metric string) map[string]bool

// Request is one chart compilation.
type Request struct {
	Spec    *v1alpha1.ChartSpec
	Catalog *catalog.Catalog
	// Vars maps a label to selected values; empty values add no matcher.
	Vars   map[string][]string
	Scope  Scope
	Step   time.Duration
	Labels Labels
}

// Query is one PromQL expression with presentation hints.
type Query struct {
	Role presentation.Role `json:"role,omitempty"`
	Fill bool              `json:"fill,omitempty"`

	Expr   string `json:"expr"`
	Legend string `json:"legend,omitempty"`
	Color  string `json:"color,omitempty"`
	Dashed bool   `json:"dashed,omitempty"`
	// GroupBy lists the labels the final aggregation keeps.
	GroupBy []string `json:"groupBy,omitempty"`
	// Kind of the source family (rate, line, ...).
	Kind string `json:"kind"`
	// Meter and Role place a meters query: role used, free or capacity.
	Meter     int    `json:"meter,omitempty"`
	MeterPart string `json:"meterPart,omitempty"`
	// Unit of a meter's values.
	Unit string `json:"unit,omitempty"`
}

// groupBy returns the labels kept by the last aggregation that applies.
func groupBy(agg, then *v1alpha1.Aggregate) []string {
	if then != nil {
		return then.By
	}
	if agg != nil {
		return agg.By
	}
	return nil
}

// KindMeters is the plan kind of a meters chart.
const KindMeters = "meters"

// EnrichPlan is a backend left join with an info metric.
type EnrichPlan struct {
	Expr   string   `json:"expr"`
	Keys   []string `json:"keys"`
	Labels []string `json:"labels"`
}

// Plan is a compiled chart.
type Plan struct {
	Kind    string          `json:"kind"`
	Unit    string          `json:"unit"`
	Title   string          `json:"title"`
	Instant bool            `json:"instant"`
	Queries []Query         `json:"queries"`
	Enrich  *EnrichPlan     `json:"enrich,omitempty"`
	Family  *catalog.Family `json:"family,omitempty"`
	// Variables the chart is not filtered by, because its series lack them.
	Unfiltered []string `json:"unfiltered,omitempty"`
	// OutOfScope is set when an external-label variable excludes this
	// Prometheus (for example another cluster was selected).
	OutOfScope string `json:"outOfScope,omitempty"`
	// Age: values are seconds since the timestamp, measured at each scrape.
	Age      bool          `json:"age,omitempty"`
	Window   time.Duration `json:"window"`
	Warnings []string      `json:"warnings,omitempty"`
}

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Error is a configuration error shown on the chart.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

type missingMetricError struct{ job, name string }

func (e *missingMetricError) Error() string {
	if e.job == v1alpha1.AllJobs {
		return fmt.Sprintf("metric %s is not discovered in any job", e.name)
	}
	return fmt.Sprintf("metric %s is not discovered in job %s", e.name, e.job)
}

type compiler struct {
	req      *Request
	plan     *Plan
	window   time.Duration
	filtered map[string]bool
}

func q(s string) string { return strconv.Quote(s) }

func matcherExpr(label string, m v1alpha1.Matcher) (string, error) {
	if !labelName.MatchString(label) || label == "job" || label == "__name__" {
		return "", errf("invalid match label %q", label)
	}
	alt := func(values []string) string {
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = regexp.QuoteMeta(v)
		}
		return strings.Join(parts, "|")
	}
	check := func(re string) error {
		if _, err := regexp.Compile("^(?:" + re + ")$"); err != nil {
			return errf("invalid regex for %s: %v", label, err)
		}
		return nil
	}
	switch {
	case m.Eq != nil:
		return label + "=" + q(*m.Eq), nil
	case m.Ne != nil:
		return label + "!=" + q(*m.Ne), nil
	case m.Re != nil:
		return label + "=~" + q(*m.Re), check(*m.Re)
	case m.Nre != nil:
		return label + "!~" + q(*m.Nre), check(*m.Nre)
	case m.In != nil:
		return label + "=~" + q(alt(m.In)), nil
	case m.NotIn != nil:
		return label + "!~" + q(alt(m.NotIn)), nil
	}
	return "", errf("empty matcher for %s", label)
}

// selector renders metric{job="...",...} for one job and metric.
func (c *compiler) selector(job, metric string, fixed map[string]string, match map[string]v1alpha1.Matcher) (string, error) {
	j, ok := c.req.Catalog.Jobs[job]
	if !ok {
		return "", errf("job %q is not discovered", job)
	}
	parts := []string{"job=" + q(job)}
	for _, k := range v1alpha1.SortedKeys(fixed) {
		parts = append(parts, k+"="+q(fixed[k]))
	}
	for _, k := range v1alpha1.SortedKeys(match) {
		m, err := matcherExpr(k, match[k])
		if err != nil {
			return "", err
		}
		parts = append(parts, m)
	}
	var present map[string]bool
	if c.req.Labels != nil {
		present = c.req.Labels(job, metric)
	}
	if scope := c.req.Scope; scope.Strict && !scope.All {
		label := scope.tenantLabel(c.req.Catalog, j)
		switch {
		case present == nil:
			return "", &AuthorizationError{Msg: fmt.Sprintf("the labels of %s (%s) are unknown, so this link cannot show it", metric, job)}
		case !present[label]:
			return "", &AuthorizationError{Msg: fmt.Sprintf("%s (%s) has no %s label; this link shows only %s %s", metric, job, label, label, strings.Join(scope.Namespaces, ", "))}
		}
	}
	for _, label := range v1alpha1.SortedKeys(c.req.Vars) {
		values := c.req.Vars[label]
		if len(values) == 0 {
			continue
		}
		if _, external := c.req.Catalog.ExternalLabels[label]; external {
			continue
		}
		if present != nil && !present[label] {
			continue
		}
		if _, pinned := match[label]; pinned {
			continue
		}
		c.filtered[label] = true
		if len(values) == 1 {
			parts = append(parts, label+"="+q(values[0]))
		} else {
			m, _ := matcherExpr(label, v1alpha1.Matcher{In: values})
			parts = append(parts, m)
		}
	}
	if tenant, err := c.tenantMatcher(j); err != nil {
		return "", err
	} else if tenant != "" {
		parts = append(parts, tenant)
	}
	return metric + "{" + strings.Join(parts, ",") + "}", nil
}

func (c *compiler) tenantMatcher(j *catalog.Job) (string, error) {
	if c.req.Scope.All {
		return "", nil
	}
	if j.TenancyUnknown {
		return "", errf("tenancy of job %q is unknown because its monitors could not be read", j.Name)
	}
	label := c.req.Scope.tenantLabel(c.req.Catalog, j)
	if label == "" {
		return "", nil
	}
	if !labelName.MatchString(label) {
		return "", errf("job %q has an invalid tenant label", j.Name)
	}
	if c.req.Scope.Strict && len(c.req.Scope.Namespaces) == 0 {
		return "", &AuthorizationError{Msg: "this link has no namespaces"}
	}
	return label + "=~" + q(c.req.Scope.Matcher()), nil
}

func (c *compiler) family(job, name string) (*catalog.Family, error) {
	f, ok := c.req.Catalog.Family(job, name)
	if !ok {
		return nil, &missingMetricError{job: job, name: name}
	}
	if f.Kind == catalog.KindUnsupported {
		// An explicit numeric mapping supplies the interpretation missing
		// from untyped scalar metadata. Counters and histograms stay typed.
		if f.Untyped && c.req.Spec.Render == "duration" && c.req.Spec.Duration != nil {
			copy := *f
			copy.Kind = catalog.KindLine
			return &copy, nil
		}
		return nil, errf("metric %s in job %s is unsupported: %s", name, job, f.Reason)
	}
	return f, nil
}

func (c *compiler) windowFor(job string) time.Duration {
	w := 4 * c.req.Catalog.ScrapeInterval(job)
	if c.req.Step > w {
		w = c.req.Step
	}
	if w < time.Minute {
		w = time.Minute
	}
	if w > c.window {
		c.window = w
	}
	return w
}

func duration(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Second), 10) + "s"
}

func aggregate(a *v1alpha1.Aggregate, inner string, keep ...string) (string, error) {
	if a == nil {
		return inner, nil
	}
	labels := a.By
	clause := "by"
	if len(a.Without) > 0 {
		labels, clause = a.Without, "without"
	}
	all := append([]string{}, labels...)
	if clause == "by" {
		for _, k := range keep {
			if !containsStr(all, k) {
				all = append(all, k)
			}
		}
	}
	for _, l := range all {
		if !labelName.MatchString(l) {
			return "", errf("invalid aggregation label %q", l)
		}
	}
	return fmt.Sprintf("%s %s (%s) (%s)", a.Op, clause, strings.Join(all, ","), inner), nil
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// base compiles one family to its unaggregated expression and kind.
func (c *compiler) base(job, name string, match map[string]v1alpha1.Matcher, view string, where *v1alpha1.Where) (string, *catalog.Family, string, error) {
	if job == "*" {
		var expressions []string
		var first *catalog.Family
		var firstKind string
		for _, ref := range c.req.Catalog.FamilyRefs(job, name) {
			expr, fam, kind, err := c.base(ref.Job, ref.Name, match, view, where)
			if err != nil {
				return "", nil, "", err
			}
			if first == nil {
				first, firstKind = fam, kind
			} else if fam.Kind != first.Kind || fam.Unit != first.Unit || fam.Encoding != first.Encoding || fam.Timestamp != first.Timestamp || fam.Runtime != first.Runtime || fam.Activity != first.Activity || fam.StateLabel != first.StateLabel || !maps.Equal(fam.States, first.States) || fam.Scale != first.Scale {
				return "", nil, "", errf("family %s has incompatible semantics across jobs", name)
			}
			expressions = append(expressions, "("+expr+")")
		}
		if first == nil {
			return "", nil, "", &missingMetricError{job: job, name: name}
		}
		return strings.Join(expressions, " or "), first, firstKind, nil
	}
	f, err := c.family(job, name)
	if err != nil {
		return "", nil, "", err
	}
	// Compile each committed selector tuple independently, then union before
	// chart-level aggregation. This also keeps rate ranges and joins valid.
	if len(f.ArchiveSelectors) > 0 {
		var expressions []string
		kind := f.Kind
		for _, selector := range f.ArchiveSelectors {
			family := *f
			family.ArchiveSelectors = nil
			family.FixedLabels = maps.Clone(f.FixedLabels)
			if family.FixedLabels == nil {
				family.FixedLabels = map[string]string{}
			}
			for k, v := range selector {
				family.FixedLabels[k] = v
			}
			cat := *c.req.Catalog
			cat.Families = maps.Clone(cat.Families)
			cat.Families[job] = maps.Clone(cat.Families[job])
			cat.Families[job][name] = &family
			req := *c.req
			req.Catalog = &cat
			child := *c
			child.req = &req
			expr, _, k, err := child.base(job, name, match, view, where)
			if err != nil {
				return "", nil, "", err
			}
			kind = k
			expressions = append(expressions, "("+expr+")")
		}
		return "(" + strings.Join(expressions, " or ") + ")", f, kind, nil
	}
	merged := map[string]v1alpha1.Matcher{}
	for k, v := range c.req.Spec.Match {
		merged[k] = v
	}
	for k, v := range match {
		merged[k] = v
	}
	kind := f.Kind
	var expr string
	switch f.Kind {
	case catalog.KindHeatmap:
		if view == "mean" || view == "quantile" {
			expr, err = c.histogramStatistic(job, f, merged, view)
			if err != nil {
				return "", nil, "", err
			}
			kind = catalog.KindLine
			break
		}
		metric := f.Metric() + "_bucket"
		if f.Encoding == "native" {
			metric = f.Metric()
		}
		sel, err := c.selector(job, metric, f.FixedLabels, merged)
		if err != nil {
			return "", nil, "", err
		}
		expr = fmt.Sprintf("rate(%s[%s])", sel, duration(c.windowFor(job)))
	case catalog.KindRate:
		sel, err := c.selector(job, f.Metric(), f.FixedLabels, merged)
		if err != nil {
			return "", nil, "", err
		}
		if view == "cumulative" {
			expr, kind = sel, catalog.KindLine
		} else {
			expr = fmt.Sprintf("rate(%s[%s])", sel, duration(c.windowFor(job)))
		}
	default:
		sel, err := c.selector(job, f.Metric(), f.FixedLabels, merged)
		if err != nil {
			return "", nil, "", err
		}
		expr = sel
		// Timestamp gauges chart the age of the timestamp at each scrape.
		// timestamp() uses the sample's own time, so a step finer than the
		// scrape interval repeats the value instead of adding staleness.
		if f.Timestamp && c.req.Spec.Render == "countdown" {
			expr = fmt.Sprintf("(%s > 0) - time()", sel)
		} else if f.Timestamp && view != "latest" && c.req.Spec.Render != "runtime" && (!(f.Runtime || f.Activity) || c.req.Spec.Render == "line" || c.req.Spec.Render == "area") {
			expr = fmt.Sprintf("timestamp(%s) - %s", sel, sel)
			c.plan.Age = true
		}
	}
	if f.Scale != 0 && f.Scale != 1 {
		expr = fmt.Sprintf("(%s) * %s", expr, strconv.FormatFloat(f.Scale, 'g', -1, 64))
	}
	// where filters the source series before any aggregation, so its keys
	// must be labels of the raw series.
	if !(f.Kind == catalog.KindHeatmap && (view == "mean" || view == "quantile")) {
		if expr, err = c.where(expr, where); err != nil {
			return "", nil, "", err
		}
	}
	return expr, f, kind, nil
}

// histogramStatistic computes weighted means or quantiles from rates. Classic
// buckets and native histograms pool observations before the final statistic.
func (c *compiler) histogramStatistic(job string, f *catalog.Family, match map[string]v1alpha1.Matcher, view string) (string, error) {
	spec := c.req.Spec
	if view == "mean" && f.Encoding == "classic" && !f.MeanAvailable {
		return "", errf("average is unavailable: this histogram does not expose both _sum and _count")
	}
	if spec.Aggregate != nil && spec.Aggregate.Op != "sum" {
		return "", errf("histogram statistics require sum aggregation to pool observations")
	}
	if spec.Then != nil {
		return "", errf("histogram statistics use aggregate.by for pooling, not then")
	}
	rate := func(metric string) (string, error) {
		sel, err := c.selector(job, metric, f.FixedLabels, match)
		if err != nil {
			return "", err
		}
		expr := fmt.Sprintf("rate(%s[%s])", sel, duration(c.windowFor(job)))
		return c.where(expr, spec.Where)
	}
	if f.Encoding == "native" {
		expr, err := rate(f.Metric())
		if err != nil {
			return "", err
		}
		expr, err = aggregate(spec.Aggregate, expr)
		if err != nil {
			return "", err
		}
		if view == "mean" {
			return fmt.Sprintf("histogram_sum(%s) / histogram_count(%s)", expr, expr), nil
		}
		return fmt.Sprintf("histogram_quantile(%s, %s)", strconv.FormatFloat(*spec.Quantile, 'g', -1, 64), expr), nil
	}
	if view == "mean" {
		sum, err := rate(f.Metric() + "_sum")
		if err != nil {
			return "", err
		}
		count, err := rate(f.Metric() + "_count")
		if err != nil {
			return "", err
		}
		sum, err = aggregate(spec.Aggregate, sum)
		if err != nil {
			return "", err
		}
		count, err = aggregate(spec.Aggregate, count)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s) / (%s)", sum, count), nil
	}
	buckets, err := rate(f.Metric() + "_bucket")
	if err != nil {
		return "", err
	}
	if spec.Aggregate != nil {
		buckets, err = aggregate(spec.Aggregate, buckets, "le")
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("histogram_quantile(%s, %s)", strconv.FormatFloat(*spec.Quantile, 'g', -1, 64), buckets), nil
}

// infoSelectors matches active info series, expanding an omitted job into one
// exact selector per discovered job.
func (c *compiler) infoSelectors(job, name string, match map[string]v1alpha1.Matcher) (string, error) {
	refs := c.req.Catalog.FamilyRefs(job, name)
	if len(refs) == 0 {
		return "", &missingMetricError{job: job, name: name}
	}
	var out []string
	for _, ref := range refs {
		sel, err := c.selector(ref.Job, ref.Name, nil, match)
		if err != nil {
			return "", err
		}
		out = append(out, sel+" == 1")
	}
	return strings.Join(out, " or "), nil
}

func (c *compiler) where(expr string, w *v1alpha1.Where) (string, error) {
	if w == nil {
		return expr, nil
	}
	job := w.Job
	if job == "" {
		// Same-exporter info metric by default.
		job = firstJob(c.req.Spec)
	}
	for _, k := range w.Keys {
		if !labelName.MatchString(k) {
			return "", errf("invalid where key %q", k)
		}
	}
	info, err := c.infoSelectors(job, w.Info, w.Match)
	if err != nil {
		return "", err
	}
	keys := strings.Join(w.Keys, ",")
	return fmt.Sprintf("(%s) and on (%s) group by (%s) (%s)", expr, keys, keys, info), nil
}

// pipeline applies the aggregation to one source.
func (c *compiler) pipeline(expr string, agg *v1alpha1.Aggregate, kind, encoding string) (string, error) {
	var keep []string
	if kind == catalog.KindHeatmap {
		// Classic buckets aggregate by le; native histograms aggregate as
		// whole histograms, reducing to a common schema.
		if encoding == "classic" {
			keep = []string{"le"}
		}
		if agg == nil {
			agg = &v1alpha1.Aggregate{Op: "sum"}
		}
	}
	return aggregate(agg, expr, keep...)
}

// combine folds a difference or sum over aggregated families; ratios take two.
func (c *compiler) combine(cb *v1alpha1.Combine, match map[string]v1alpha1.Matcher, view string, where *v1alpha1.Where, agg *v1alpha1.Aggregate) (string, *catalog.Family, string, error) {
	var sides []string
	var first *catalog.Family
	kind := ""
	for _, ref := range cb.Of {
		expr, f, k, err := c.base(ref.Job, ref.Name, match, view, where)
		if err != nil {
			return "", nil, "", err
		}
		if k != catalog.KindRate && k != catalog.KindLine {
			return "", nil, "", errf("combine takes rate or line families; %s is %s", ref.Name, k)
		}
		if expr, err = aggregate(agg, expr); err != nil {
			return "", nil, "", err
		}
		sides = append(sides, expr)
		if first == nil {
			first, kind = f, k
		}
	}
	op := map[string]string{"difference": "-", "ratio": "/", "sum": "+"}[cb.Op]
	if cb.Op == "ratio" {
		kind = catalog.KindLine
		if cb.Denominator == "positive" {
			sides[1] = "(" + sides[1] + ") > 0"
		}
	}
	expr := fmt.Sprintf("(%s) %s (%s)", sides[0], op, sides[1])
	for _, side := range sides[2:] {
		expr = fmt.Sprintf("(%s) %s (%s)", expr, op, side)
	}
	return expr, first, kind, nil
}

// Compile builds the plan for one chart.
func Compile(req *Request) (*Plan, error) {
	spec := req.Spec
	if err := spec.Validate(); err != nil {
		return nil, &Error{Msg: err.Error()}
	}
	c := &compiler{req: req, plan: &Plan{Title: spec.Title}, filtered: map[string]bool{}}
	p := c.plan
	for label, values := range req.Vars {
		if ext, ok := req.Catalog.ExternalLabels[label]; ok && len(values) > 0 && !containsStr(values, ext) {
			p.OutOfScope = fmt.Sprintf("%s %s is served by another Anafarg", label, strings.Join(values, ", "))
		}
	}
	switch {
	case spec.Metric != nil:
		expr, f, kind, err := c.base(spec.Metric.Job, spec.Metric.Name, nil, spec.View, spec.Where)
		if err != nil {
			return nil, err
		}
		if spec.Metric.Type != "" && spec.Metric.Type != f.Kind {
			return nil, errf("%s is discovered as %s, not %s", spec.Metric, f.Kind, spec.Metric.Type)
		}
		p.Family, p.Kind, p.Unit = f, kind, f.Unit
		if p.Title == "" {
			p.Title = f.Title
		}
		if p.Title == "" {
			p.Title = f.Name
		}
		if (spec.View == "mean" || spec.View == "quantile") && f.Kind != catalog.KindHeatmap {
			return nil, errf("%s view requires a histogram", spec.View)
		}
		if spec.Render == "heatmap" && (f.Kind != catalog.KindHeatmap || spec.View == "mean" || spec.View == "quantile") {
			return nil, errf("heatmap rendering requires histogram buckets")
		}
		if spec.Render == "duration" && (kind != catalog.KindLine || f.Timestamp) {
			return nil, errf("duration rendering requires an ordinary gauge")
		}
		if spec.Render == "state" && kind != catalog.KindState {
			return nil, errf("state rendering requires a state decoder")
		}
		if f.Kind == catalog.KindInfo && spec.Render != "" && spec.Render != "auto" && spec.Render != "table" {
			return nil, errf("info metrics render as tables")
		}
		if (f.Runtime || f.Activity) && spec.Aggregate != nil && !p.Age && spec.View != "latest" && !(f.Activity && (spec.Aggregate.Op == "min" || spec.Aggregate.Op == "max")) {
			return nil, errf("aggregate timestamp ages using render: line or area, not timestamp intervals")
		}
		if spec.Render == "runtime" && !f.Timestamp {
			return nil, errf("runtime rendering requires a timestamp metric")
		}
		if spec.Render == "countdown" && (!f.Timestamp || spec.View != "" || spec.Aggregate != nil) {
			return nil, errf("countdown rendering requires an unaggregated timestamp metric")
		}
		if f.Kind == catalog.KindHeatmap && (spec.View == "mean" || spec.View == "quantile") {
			// Pool distributions before calculating a mean or quantile, never after.
		} else if kind == catalog.KindState && spec.Aggregate != nil && f.StateLabel != "" {
			// Deduplicate one-hot exporters while preserving the state label.
			if spec.Aggregate.Op != "max" || len(spec.Aggregate.Without) > 0 {
				return nil, errf("one-hot state aggregation requires max by entity labels")
			}
			expr, err = aggregate(spec.Aggregate, expr, f.StateLabel)
		} else if kind == catalog.KindState || kind == catalog.KindInfo {
			if spec.Aggregate != nil {
				p.Warnings = append(p.Warnings, "aggregation does not apply to "+kind+" charts")
			}
		} else {
			expr, err = c.pipeline(expr, spec.Aggregate, kind, f.Encoding)
			if err == nil && spec.Then != nil {
				expr, err = aggregate(spec.Then, expr)
			}
		}
		if err != nil {
			return nil, err
		}
		p.Queries = []Query{{Expr: expr, Kind: kind, GroupBy: groupBy(spec.Aggregate, spec.Then)}}
	case len(spec.Series) > 0:
		for _, s := range spec.Series {
			where := spec.Where
			if s.Where != nil {
				where = s.Where
			}
			agg := spec.Aggregate
			if s.Aggregate != nil {
				agg = s.Aggregate
			}
			var expr, kind string
			var f *catalog.Family
			var err error
			if s.Combine != nil {
				expr, f, kind, err = c.combine(s.Combine, s.Match, spec.View, where, agg)
			} else {
				expr, f, kind, err = c.base(s.Job, s.Name, s.Match, spec.View, where)
				if err == nil {
					if kind == catalog.KindHeatmap || kind == catalog.KindState || kind == catalog.KindInfo {
						return nil, errf("series overlays take rate or line families; %s is %s", s.Name, kind)
					}
					expr, err = c.pipeline(expr, agg, kind, f.Encoding)
				}
			}
			if err == nil && spec.Then != nil {
				expr, err = aggregate(spec.Then, expr)
			}
			if err != nil {
				var missing *missingMetricError
				if s.Optional && errors.As(err, &missing) {
					p.Warnings = append(p.Warnings, err.Error()+"; optional series omitted")
					continue
				}
				return nil, err
			}
			legend := s.Legend
			if legend == "" {
				legend = s.Name
			}
			if legend == "" {
				legend = s.Combine.Of[0].Name + " " + s.Combine.Op
			}
			if s.Legend == "" && s.Role != "" {
				legend = s.Role.Label()
			}
			fill, dashed := s.Role.Fill(), s.Role.Reference()
			if s.Fill != nil {
				fill = *s.Fill
			}
			if s.Dashed != nil {
				dashed = *s.Dashed
			}
			p.Queries = append(p.Queries, Query{Expr: expr, Legend: legend, Color: s.Color, Role: s.Role, Fill: fill, Dashed: dashed, Kind: kind, GroupBy: groupBy(agg, spec.Then)})
			if p.Family == nil {
				p.Family, p.Kind, p.Unit = f, catalog.KindLine, f.Unit
				if kind == catalog.KindRate {
					p.Kind = catalog.KindRate
				}
			}
		}
		if len(p.Queries) == 0 {
			return nil, errf("no discovered series are available for this chart")
		}
		if p.Title == "" {
			p.Title = spec.Series[0].Name
		}
	case len(spec.Meters) > 0:
		for i, m := range spec.Meters {
			parts := []struct {
				ref  *v1alpha1.FamilyRef
				role string
			}{{m.Used, "used"}, {m.Free, "free"}, {&m.Capacity, "capacity"}}
			for _, part := range parts {
				if part.ref == nil {
					continue
				}
				expr, f, _, err := c.base(part.ref.Job, part.ref.Name, nil, "cumulative", spec.Where)
				if err != nil {
					return nil, err
				}
				if expr, err = aggregate(spec.Aggregate, expr); err != nil {
					return nil, err
				}
				unit := m.Unit
				if unit == "" {
					unit = f.Unit
				}
				p.Queries = append(p.Queries, Query{Expr: expr, Kind: KindMeters, Meter: i, MeterPart: part.role, Legend: m.Title, Unit: unit})
				if p.Family == nil {
					p.Family = f
				}
			}
		}
		p.Kind, p.Instant = KindMeters, true
		if p.Title == "" {
			p.Title = spec.Meters[0].Title
		}
	case spec.Combine != nil:
		expr, f, kind, err := c.combine(spec.Combine, nil, spec.View, spec.Where, spec.Aggregate)
		if err != nil {
			return nil, err
		}
		p.Family, p.Kind, p.Unit = f, kind, f.Unit
		if spec.Combine.Op == "ratio" {
			p.Unit = "ratio"
		}
		if spec.Then != nil {
			if expr, err = aggregate(spec.Then, expr); err != nil {
				return nil, err
			}
		}
		p.Queries = []Query{{Expr: expr, Kind: p.Kind, GroupBy: groupBy(spec.Aggregate, spec.Then)}}
		if p.Title == "" {
			p.Title = spec.Combine.Of[0].Name + " " + spec.Combine.Op
		}
	}
	if spec.Unit != "" {
		p.Unit = spec.Unit
	}
	p.Unit = units.Normalize(p.Unit)
	if spec.View == "latest" || p.Kind == catalog.KindInfo || spec.Render == "countdown" {
		p.Instant = true
	}
	if e := spec.Enrich; e != nil {
		job := e.Job
		if job == "" {
			job = firstJob(spec)
		}
		for _, l := range append(append([]string{}, e.Keys...), e.Labels...) {
			if !labelName.MatchString(l) {
				return nil, errf("invalid enrich label %q", l)
			}
		}
		sources := e.Sources
		if e.Info != "" {
			sources = []v1alpha1.FamilyRef{{Job: job, Name: e.Info}}
		}
		var expressions []string
		for _, source := range sources {
			sourceJob := source.Job
			if sourceJob == "" {
				sourceJob = job
			}
			info, err := c.infoSelectors(sourceJob, source.Name, nil)
			if err != nil {
				return nil, err
			}
			expressions = append(expressions, info)
		}
		p.Enrich = &EnrichPlan{Expr: strings.Join(expressions, " or "), Keys: e.Keys, Labels: e.Labels}
	}
	for label, values := range req.Vars {
		if len(values) == 0 || c.filtered[label] {
			continue
		}
		if _, ext := req.Catalog.ExternalLabels[label]; ext {
			continue
		}
		p.Unfiltered = append(p.Unfiltered, label)
	}
	sort.Strings(p.Unfiltered)
	p.Window = c.window
	for _, qq := range p.Queries {
		if err := Check(qq.Expr, req.Catalog, req.Scope); err != nil {
			return nil, err
		}
	}
	if p.Enrich != nil {
		if err := Check(p.Enrich.Expr, req.Catalog, req.Scope); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func firstJob(spec *v1alpha1.ChartSpec) string {
	fams := spec.Families()
	if len(fams) == 0 {
		return ""
	}
	return fams[0].Job
}

// Selector returns the checked selector of one family with the request's
// variables and tenant scope, for label-value lookups.
func Selector(req *Request, job, name string) (string, error) {
	c := &compiler{req: req, plan: &Plan{}, filtered: map[string]bool{}}
	f, err := c.family(job, name)
	if err != nil {
		return "", err
	}
	metric := f.Metric()
	if f.Kind == catalog.KindHeatmap && f.Encoding == "classic" {
		metric += "_bucket"
	}
	var match map[string]v1alpha1.Matcher
	if req.Spec != nil {
		match = req.Spec.Match
	}
	if len(f.ArchiveSelectors) > 0 {
		var expressions []string
		for _, selector := range f.ArchiveSelectors {
			fixed := maps.Clone(f.FixedLabels)
			if fixed == nil {
				fixed = map[string]string{}
			}
			for k, v := range selector {
				fixed[k] = v
			}
			sel, err := c.selector(job, metric, fixed, match)
			if err != nil {
				return "", err
			}
			expressions = append(expressions, sel)
		}
		sel := strings.Join(expressions, " or ")
		return sel, Check(sel, req.Catalog, req.Scope)
	}
	sel, err := c.selector(job, metric, f.FixedLabels, match)
	if err != nil {
		return "", err
	}
	return sel, Check(sel, req.Catalog, req.Scope)
}

// JobSelector returns the checked selector of every series of one job, with
// the viewer's tenant scope, for label discovery in the explorer.
func JobSelector(cat *catalog.Catalog, scope Scope, job string) (string, error) {
	c := &compiler{req: &Request{Catalog: cat, Scope: scope}, plan: &Plan{}, filtered: map[string]bool{}}
	j, ok := cat.Jobs[job]
	if !ok {
		return "", errf("job %q is not discovered", job)
	}
	if cat.ArchiveDatasets != nil {
		var expressions []string
		for _, d := range cat.ArchiveDatasets {
			fixed := maps.Clone(d.Labels)
			fixed[cat.NamespaceLabel] = d.Namespace
			sel, err := c.selector(job, "", fixed, nil)
			if err != nil {
				return "", err
			}
			expressions = append(expressions, sel)
		}
		if len(expressions) == 0 {
			return "", errf("no readable recordings")
		}
		sel := strings.Join(expressions, " or ")
		return sel, Check(sel, cat, scope)
	}
	parts := []string{"job=" + q(job)}
	tenant, err := c.tenantMatcher(j)
	if err != nil {
		return "", err
	}
	if tenant != "" {
		parts = append(parts, tenant)
	}
	sel := "{" + strings.Join(parts, ",") + "}"
	return sel, Check(sel, cat, scope)
}
