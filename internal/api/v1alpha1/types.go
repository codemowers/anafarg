// Package v1alpha1 defines the anafarg.codemowers.io/v1alpha1 resources.
//
// Only the cluster-scoped kinds are implemented. Namespaced Chart and
// Dashboard reuse ChartSpec and DashboardSpec unchanged when they are added;
// their references then resolve within the object's namespace.
package v1alpha1

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/presentation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	Group   = "anafarg.codemowers.io"
	Version = "v1alpha1"

	KindClusterChart         = "ClusterChart"
	KindClusterDashboard     = "ClusterDashboard"
	KindClusterDashboardLink = "ClusterDashboardLink"
	KindDashboardLink        = "DashboardLink"

	ResourceClusterCharts         = "clustercharts"
	ResourceClusterDashboards     = "clusterdashboards"
	ResourceClusterDashboardLinks = "clusterdashboardlinks"
	ResourceDashboardLinks        = "dashboardlinks"
)

// ObjectRef names a namespaced object from a cluster-scoped resource.
type ObjectRef struct {
	Kind      string `json:"kind,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

func (r ObjectRef) String() string {
	if r.Kind != "" && r.Kind != "Prometheus" {
		return r.SourcePath()
	}
	return r.Namespace + "/" + r.Name
}

type ClusterChart struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ChartSpec `json:"spec"`
}

type ClusterDashboard struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              DashboardSpec `json:"spec"`
}

// FamilyRef names a discovered metric family exactly as the catalog lists it.
type FamilyRef struct {
	// Job is an exact scrape job. Omit it to union this family across discovered
	// jobs; an empty job selects series without a job label.
	Job  string `json:"job,omitempty"`
	Name string `json:"name"`
	// Type optionally asserts the discovered chart type.
	Type string `json:"type,omitempty"`
}

func (f FamilyRef) String() string { return f.Job + "/" + f.Name }

// SeriesRef is one family of a same-unit overlay, or a derived value of
// two families when Combine is set.
type SeriesRef struct {
	Optional bool              `json:"optional,omitempty"`
	Role     presentation.Role `json:"role,omitempty"`
	Fill     *bool             `json:"fill,omitempty"`

	Job     string             `json:"job,omitempty"`
	Name    string             `json:"name,omitempty"`
	Combine *Combine           `json:"combine,omitempty"`
	Legend  string             `json:"legend,omitempty"`
	Match   map[string]Matcher `json:"match,omitempty"`
	// Aggregate overrides the chart's aggregation for this series, for
	// example to sum capacity by node while usage is summed by pod.
	Aggregate *Aggregate `json:"aggregate,omitempty"`
	// Color is an explicit CSS color for this series.
	Color string `json:"color,omitempty"`
	// Dashed controls stroke style only; Role controls reference semantics.
	Dashed *bool `json:"dashed,omitempty"`
	// Where overrides the chart's where for this series.
	Where *Where `json:"where,omitempty"`
}

type Combine struct {
	// difference, ratio or sum.
	Op string      `json:"op"`
	Of []FamilyRef `json:"of"`
	// positive drops series whose ratio denominator is zero or negative.
	Denominator string `json:"denominator,omitempty"`
}

// Meter is one used-of-capacity column of a meters chart, such as disk
// space or inodes. Used or Free is given; with Free, used is capacity - free.
type Meter struct {
	Title    string     `json:"title"`
	Used     *FamilyRef `json:"used,omitempty"`
	Free     *FamilyRef `json:"free,omitempty"`
	Capacity FamilyRef  `json:"capacity"`
	// Unit overrides the capacity family's unit.
	Unit string `json:"unit,omitempty"`
}

type Aggregate struct {
	// sum, avg, min, max or count.
	Op      string   `json:"op"`
	By      []string `json:"by,omitempty"`
	Without []string `json:"without,omitempty"`
}

type Top struct {
	Others   bool    `json:"others,omitempty"`
	Count    int     `json:"count,omitempty"`
	MinShare float64 `json:"minShare,omitempty"`
	At       string  `json:"at,omitempty"`
}

// Where keeps series that have a matching active info/state series.
type Where struct {
	Info  string             `json:"info"`
	Job   string             `json:"job,omitempty"`
	Keys  []string           `json:"keys"`
	Match map[string]Matcher `json:"match,omitempty"`
}

// Enrich adds info labels with a left join; unmatched series remain.
type Enrich struct {
	Info    string      `json:"info,omitempty"`
	Sources []FamilyRef `json:"sources,omitempty"`
	Job     string      `json:"job,omitempty"`
	Keys    []string    `json:"keys"`
	Labels  []string    `json:"labels"`
}

type Column struct {
	Label string `json:"label"`
	Title string `json:"title,omitempty"`
}

// Band marks a value interval: Min is inclusive, Max exclusive; nil is unbounded.
type Band struct {
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	Color string   `json:"color"`
	Label string   `json:"label,omitempty"`
}

type Threshold struct {
	Value float64 `json:"value"`
	Color string  `json:"color,omitempty"`
	Label string  `json:"label,omitempty"`
}

// ChartSpec is shared by ClusterChart, inline dashboard charts and the
// future namespaced Chart.
// ColorStop maps a usage ratio to a color, interpolated between stops.
type ColorStop struct {
	Value float64 `json:"value"`
	Color string  `json:"color"`
}

type Snapshot struct {
	By []string `json:"by"`
}

// Duration maps exact gauge values to labeled intervals. Unmapped and missing
// samples leave gaps; interval lengths describe the observed query window.
type Duration struct {
	Values []DurationValue `json:"values"`
}

type DurationValue struct {
	Value float64 `json:"value"`
	Label string  `json:"label"`
	Color string  `json:"color,omitempty"`
}

type ChartSpec struct {
	// LabelSyntax selects browser-only syntax highlighting for label values.
	LabelSyntax       map[string]string    `json:"labelSyntax,omitempty"`
	Geo               *GeoSource           `json:"geo,omitempty"`
	Dataset           string               `json:"dataset,omitempty"`
	DataSourceRef     *ObjectRef           `json:"dataSourceRef,omitempty"`
	TimeAxis          string               `json:"timeAxis,omitempty"`
	Duration          *Duration            `json:"duration,omitempty"`
	Details           *presentation.Detail `json:"details,omitempty"`
	ReferenceRevealAt *float64             `json:"referenceRevealAt,omitempty"`
	ReferenceView     string               `json:"referenceView,omitempty"`
	Snapshot          *Snapshot            `json:"snapshot,omitempty"`
	Title             string               `json:"title,omitempty"`
	Description       string               `json:"description,omitempty"`
	PrometheusRef     *ObjectRef           `json:"prometheusRef,omitempty"`

	// Exactly one source.
	Metric  *FamilyRef  `json:"metric,omitempty"`
	Series  []SeriesRef `json:"series,omitempty"`
	Combine *Combine    `json:"combine,omitempty"`
	// Meters renders a table of used/capacity bars per entity, fullest first.
	Meters []Meter `json:"meters,omitempty"`
	// ColorScale controls usage meter colors on the 0–1 ratio scale.
	ColorScale []ColorStop `json:"colorScale,omitempty"`

	Match     map[string]Matcher `json:"match,omitempty"`
	Aggregate *Aggregate         `json:"aggregate,omitempty"`
	Then      *Aggregate         `json:"then,omitempty"`
	Top       *Top               `json:"top,omitempty"`
	Where     *Where             `json:"where,omitempty"`
	Enrich    *Enrich            `json:"enrich,omitempty"`
	// "" (discovered default), cumulative or latest.
	View     string   `json:"view,omitempty"`
	Render   string   `json:"render,omitempty"`
	Quantile *float64 `json:"quantile,omitempty"`

	Stack bool `json:"stack,omitempty"`
	// Smooth averages lines over a few minutes and draws them as curves.
	// Defaults to true for rate charts, which flap between quantised levels
	// at low counts; state charts are never smoothed.
	StateOrder []string `json:"stateOrder,omitempty"`
	HideZero   bool     `json:"hideZero,omitempty"`
	Smooth     *bool    `json:"smooth,omitempty"`
	Legend     []string `json:"legend,omitempty"`
	Columns    []Column `json:"columns,omitempty"`
	// Unit overrides the discovered unit, e.g. bytes, seconds, ratio.
	Unit       string      `json:"unit,omitempty"`
	Min        *float64    `json:"min,omitempty"`
	Max        *float64    `json:"max,omitempty"`
	Bands      []Band      `json:"bands,omitempty"`
	Thresholds []Threshold `json:"thresholds,omitempty"`
	// Colors maps legend text to an explicit CSS color.
	Colors map[string]string `json:"colors,omitempty"`
	// ColorBy hashes these label values to palette colors, so the same
	// entity has the same color in every chart. Inherited from the dashboard.
	ColorBy []string `json:"colorBy,omitempty"`
}

// DashboardSharing controls who may publish a ClusterDashboard.
type DashboardSharing struct {
	// Namespaced lets DashboardLinks in any namespace publish this
	// dashboard, restricted to that namespace's series.
	Namespaced bool `json:"namespaced,omitempty"`
}

type DashboardTime struct {
	Range          string `json:"range,omitempty"`
	UpdateInterval string `json:"updateInterval,omitempty"`
}

// Variable binds one series label. Context names the host-provided
// dimension (cluster, region, namespace, node, pod, workload) so an embedder
// such as Driftmower can preset and hide the selector.
type Variable struct {
	Label    string   `json:"label"`
	Title    string   `json:"title,omitempty"`
	Context  string   `json:"context,omitempty"`
	Required bool     `json:"required,omitempty"`
	Multi    bool     `json:"multi,omitempty"`
	Default  []string `json:"default,omitempty"`
	// Fixed choices; otherwise values come from Source or every chart.
	Values []string   `json:"values,omitempty"`
	Source *FamilyRef `json:"source,omitempty"`
}

type Catalog struct {
	Job     string   `json:"job"`
	Include []string `json:"include,omitempty"`
	Types   []string `json:"types,omitempty"`
	Limit   int      `json:"limit,omitempty"`
}

type Row struct {
	Children []LayoutItem `json:"children"`
}

// Repeat renders a stack of charts for each discovered label value. Columns
// is the maximum number of groups per row; narrow displays wrap whole groups.
type Repeat struct {
	By      string       `json:"by"`
	Columns int          `json:"columns,omitempty"`
	Source  *FamilyRef   `json:"source,omitempty"`
	Stack   []LayoutItem `json:"stack"`
}

// Weight grows a row child horizontally, or a stack item vertically.
// Height is the preferred base height before applying a stack weight.
type LayoutItem struct {
	// ID defaults to ChartRef; inline charts require an explicit ID.
	ID       string     `json:"id,omitempty"`
	Height   int        `json:"height,omitempty"`
	Weight   float64    `json:"weight,omitempty"`
	ChartRef string     `json:"chartRef,omitempty"`
	Chart    *ChartSpec `json:"chart,omitempty"`
	Row      *Row       `json:"row,omitempty"`
	Catalog  *Catalog   `json:"catalog,omitempty"`
	Repeat   *Repeat    `json:"repeat,omitempty"`
	// Heading starts a titled section.
	Heading string `json:"heading,omitempty"`
}

func (it LayoutItem) PanelID() string {
	if it.ID != "" {
		return it.ID
	}
	return it.ChartRef
}

type Layout struct {
	Stack []LayoutItem `json:"stack"`
}

type DashboardSpec struct {
	Dataset       string           `json:"dataset,omitempty"`
	DataSourceRef *ObjectRef       `json:"dataSourceRef,omitempty"`
	Title         string           `json:"title,omitempty"`
	Description   string           `json:"description,omitempty"`
	PrometheusRef *ObjectRef       `json:"prometheusRef,omitempty"`
	Sharing       DashboardSharing `json:"sharing,omitempty"`
	Time          DashboardTime    `json:"time,omitempty"`
	Variables     []Variable       `json:"variables,omitempty"`
	ColorBy       []string         `json:"colorBy,omitempty"`
	// Scroll false fits the dashboard to the screen: row heights stretch
	// or shrink proportionally instead of the page scrolling. Default true.
	Scroll *bool `json:"scroll,omitempty"`
	// Colors maps a colorBy label value to an explicit color, keyed by label.
	Colors map[string]map[string]string `json:"colors,omitempty"`
	Layout Layout                       `json:"layout"`
}

// Matcher is a structured label matcher: a bare string means equality.
type Matcher struct {
	Eq    *string  `json:"eq,omitempty"`
	Ne    *string  `json:"ne,omitempty"`
	Re    *string  `json:"re,omitempty"`
	Nre   *string  `json:"nre,omitempty"`
	In    []string `json:"in,omitempty"`
	NotIn []string `json:"notIn,omitempty"`
}

func (m *Matcher) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		m.Eq = &s
		return nil
	}
	type plain Matcher
	var p plain
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("matcher must be a string or one of eq, ne, re, nre, in, notIn: %w", err)
	}
	*m = Matcher(p)
	n := 0
	for _, set := range []bool{m.Eq != nil, m.Ne != nil, m.Re != nil, m.Nre != nil, m.In != nil, m.NotIn != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("matcher must set exactly one operator")
	}
	return nil
}

func (m Matcher) MarshalJSON() ([]byte, error) {
	if m.Eq != nil && m.Ne == nil && m.Re == nil && m.Nre == nil && m.In == nil && m.NotIn == nil {
		return json.Marshal(*m.Eq)
	}
	type plain Matcher
	return json.Marshal(plain(m))
}

// Eq builds an equality matcher.
func Eq(v string) Matcher { return Matcher{Eq: &v} }

// SortedKeys returns map keys in a stable order.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Families lists every family the chart source names, for validation and
// authorization reporting.
func (c *ChartSpec) Families() []FamilyRef {
	var out []FamilyRef
	if c.Geo != nil {
		out = append(out, c.Geo.Latitude, c.Geo.Longitude)
		if c.Geo.Altitude != nil {
			out = append(out, *c.Geo.Altitude)
		}
	}
	switch {
	case c.Metric != nil:
		out = append(out, *c.Metric)
	case c.Combine != nil:
		out = append(out, c.Combine.Of...)
	}
	for _, m := range c.Meters {
		for _, f := range []*FamilyRef{m.Used, m.Free, &m.Capacity} {
			if f != nil {
				out = append(out, *f)
			}
		}
	}
	for _, s := range c.Series {
		if s.Combine != nil {
			out = append(out, s.Combine.Of...)
		} else {
			out = append(out, FamilyRef{Job: s.Job, Name: s.Name})
		}
	}
	if c.Where != nil {
		out = append(out, FamilyRef{Job: c.Where.Job, Name: c.Where.Info})
	}
	if c.Enrich != nil {
		if c.Enrich.Info != "" {
			out = append(out, FamilyRef{Job: c.Enrich.Job, Name: c.Enrich.Info})
		}
		out = append(out, c.Enrich.Sources...)
	}
	return out
}

// Validate checks local invariants that do not need discovery.
func (c *ChartSpec) Validate() error {
	for label, syntax := range c.LabelSyntax {
		if !regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`).MatchString(label) || syntax != "sql" {
			return fmt.Errorf("labelSyntax requires a valid label name and sql syntax")
		}
	}
	if err := ValidateSourceRefs(c.PrometheusRef, c.DataSourceRef); err != nil {
		return err
	}
	if c.Render == "countdown" && c.Metric == nil {
		return fmt.Errorf("countdown rendering requires one timestamp metric")
	}
	if c.TimeAxis != "" && c.TimeAxis != "absolute" && c.TimeAxis != "relative" {
		return fmt.Errorf("timeAxis must be absolute or relative")
	}
	for _, recipe := range c.Legend {
		if err := labelpolicy.ValidateLegend(recipe); err != nil {
			return err
		}
	}
	if c.ReferenceRevealAt != nil && (math.IsNaN(*c.ReferenceRevealAt) || math.IsInf(*c.ReferenceRevealAt, 0) || *c.ReferenceRevealAt <= 0 || *c.ReferenceRevealAt > 1) {
		return fmt.Errorf("referenceRevealAt must be within (0,1]")
	}
	if c.Details != nil && len(c.Details.SplitBy) > 3 {
		return fmt.Errorf("details.splitBy takes at most three labels")
	}

	if c.Geo != nil {
		if err := c.Geo.Validate(); err != nil {
			return err
		}
		if c.Aggregate != nil || c.Top != nil || c.Then != nil || c.Where != nil || c.Enrich != nil {
			return fmt.Errorf("coordinate roles require direct gauge samples; aggregate them at ingestion")
		}
		if c.Render != "" && c.Render != "map" && c.Render != "map3d" {
			return fmt.Errorf("coordinate source needs map or map3d rendering")
		}
		if c.Render == "map3d" && c.Geo.Altitude == nil {
			return fmt.Errorf("map3d needs an altitude role")
		}
	} else if c.Render == "map" || c.Render == "map3d" {
		return fmt.Errorf("map rendering needs explicit geo latitude/longitude roles")
	}
	sources := 0
	if c.Geo != nil {
		sources++
	}
	if c.Metric != nil {
		sources++
	}
	if len(c.Series) > 0 {
		sources++
	}
	if c.Combine != nil {
		sources++
		if err := c.Combine.validate(); err != nil {
			return err
		}
	}
	if len(c.Meters) > 0 {
		sources++
		if len(c.Meters) > 4 {
			return fmt.Errorf("a chart takes at most 4 meters")
		}
		for _, m := range c.Meters {
			if (m.Used == nil) == (m.Free == nil) {
				return fmt.Errorf("meter %q needs exactly one of used or free", m.Title)
			}
			if m.Capacity.Name == "" {
				return fmt.Errorf("meter %q needs capacity", m.Title)
			}
		}
		if c.Aggregate == nil || len(c.Aggregate.By) == 0 {
			return fmt.Errorf("meters need aggregate.by naming the row labels")
		}
	}
	if sources != 1 {
		return fmt.Errorf("a chart needs exactly one of metric, series, combine or meters")
	}
	for _, a := range []*Aggregate{c.Aggregate, c.Then} {
		if err := a.validate(); err != nil {
			return err
		}
	}
	if c.ReferenceView != "" && !enumValid("ChartSpec.referenceView", c.ReferenceView) {
		return fmt.Errorf("referenceView must be overlay, strip or adaptive")
	}
	if c.Snapshot != nil && (len(c.Snapshot.By) == 0 || len(c.Meters) > 0) {
		return fmt.Errorf("snapshot.by requires labels and a time-series chart")
	}
	for _, s := range c.Series {
		if !s.Role.Valid() {
			return fmt.Errorf("unsupported series role %q", s.Role)
		}
		if err := s.Aggregate.validate(); err != nil {
			return err
		}
		if (s.Combine == nil) == (s.Name == "") {
			return fmt.Errorf("each series needs job/name or combine")
		}
		if err := s.Combine.validate(); err != nil {
			return err
		}
	}
	if c.Then != nil && c.Aggregate == nil {
		staged := len(c.Series) > 0
		for _, s := range c.Series {
			staged = staged && s.Aggregate != nil
		}
		if !staged {
			return fmt.Errorf("then requires aggregate")
		}
	}
	if len(c.Bands) > 16 {
		return fmt.Errorf("bands takes at most 16 intervals")
	}
	for i, band := range c.Bands {
		_, err := hex.DecodeString(strings.TrimPrefix(band.Color, "#"))
		if len(band.Color) != 7 || !strings.HasPrefix(band.Color, "#") || err != nil {
			return fmt.Errorf("band colors must be #rrggbb")
		}
		if band.Min != nil && (math.IsNaN(*band.Min) || math.IsInf(*band.Min, 0)) || band.Max != nil && (math.IsNaN(*band.Max) || math.IsInf(*band.Max, 0)) {
			return fmt.Errorf("band bounds must be finite")
		}
		if band.Min != nil && band.Max != nil && *band.Min >= *band.Max {
			return fmt.Errorf("band min must be less than max")
		}
		if i > 0 && (c.Bands[i-1].Max == nil || band.Min == nil || *band.Min < *c.Bands[i-1].Max) {
			return fmt.Errorf("bands must be ordered without overlaps")
		}
	}
	if len(c.ColorScale) > 0 {
		if len(c.Meters) == 0 || len(c.ColorScale) < 2 || len(c.ColorScale) > 16 {
			return fmt.Errorf("colorScale requires meters and 2–16 stops")
		}
		for i, stop := range c.ColorScale {
			_, err := hex.DecodeString(strings.TrimPrefix(stop.Color, "#"))
			if len(stop.Color) != 7 || !strings.HasPrefix(stop.Color, "#") || err != nil {
				return fmt.Errorf("colorScale colors must be #rrggbb")
			}
			if stop.Value < 0 || stop.Value > 1 || (i > 0 && stop.Value <= c.ColorScale[i-1].Value) {
				return fmt.Errorf("colorScale values must increase within 0–1")
			}
		}
	}
	if c.Top != nil && c.Top.Others && ((!c.Stack && c.Render != "area") || len(c.Series) > 1) {
		return fmt.Errorf("top.others requires a stacked chart with a single query")
	}
	if c.Top != nil {
		if c.Top.At != "" && !enumValid("Top.at", c.Top.At) {
			return fmt.Errorf("top.at must be end")
		}
		if c.Top.Count < 0 || c.Top.Count > 100 || (c.Top.Count == 0 && c.Top.MinShare == 0) {
			return fmt.Errorf("top needs count (1–100) or minShare")
		}
		if c.Top.MinShare > 0 && (len(c.Meters) > 0 || c.View == "latest") {
			return fmt.Errorf("top.minShare requires a time-series chart")
		}
		if c.Top.MinShare < 0 || c.Top.MinShare > 1 || (c.Top.MinShare > 0 && !c.Top.Others) {
			return fmt.Errorf("top.minShare must be in 0–1 and requires others")
		}
	}
	if c.View != "" && !enumValid("ChartSpec.view", c.View) {
		return fmt.Errorf("view must be cumulative, latest, mean or quantile")
	}
	if c.Render != "" && !enumValid("ChartSpec.render", c.Render) {
		return fmt.Errorf("unsupported render mode %q", c.Render)
	}
	if c.Render == "gauge" && len(c.Meters) == 0 {
		return fmt.Errorf("gauge rendering requires meters with usage and capacity")
	}
	if (c.Render == "duration") != (c.Duration != nil) {
		return fmt.Errorf("duration settings require render: duration, and duration rendering requires value mappings")
	}
	if c.Duration != nil {
		if c.Metric == nil || c.View != "" || len(c.Duration.Values) == 0 {
			return fmt.Errorf("duration rendering requires one metric, value mappings and no view transformation")
		}
		seen := map[float64]bool{}
		labels := map[string]bool{}
		for _, v := range c.Duration.Values {
			if math.IsNaN(v.Value) || math.IsInf(v.Value, 0) || v.Label == "" || seen[v.Value] || labels[v.Label] {
				return fmt.Errorf("duration values must be finite and have distinct values and nonempty distinct labels")
			}
			if v.Color != "" {
				_, err := hex.DecodeString(strings.TrimPrefix(v.Color, "#"))
				if len(v.Color) != 7 || !strings.HasPrefix(v.Color, "#") || err != nil {
					return fmt.Errorf("duration colors must be #rrggbb")
				}
			}
			seen[v.Value], labels[v.Label] = true, true
		}
	}
	if c.View == "quantile" && (c.Quantile == nil || math.IsNaN(*c.Quantile) || math.IsInf(*c.Quantile, 0) || *c.Quantile < 0 || *c.Quantile > 1) {
		return fmt.Errorf("quantile view requires quantile within 0–1")
	}
	if (c.View == "mean" || c.View == "quantile") && c.Metric == nil {
		return fmt.Errorf("histogram statistics require one metric source")
	}
	if c.Quantile != nil && c.View != "quantile" {
		return fmt.Errorf("quantile requires view: quantile")
	}
	if c.Where != nil {
		if err := validJob(c.Where.Job); err != nil {
			return err
		}
	}
	for _, series := range c.Series {
		if series.Where != nil {
			if err := validJob(series.Where.Job); err != nil {
				return err
			}
		}
	}
	if c.Enrich != nil {
		if err := validJob(c.Enrich.Job); err != nil {
			return err
		}
	}
	if c.Where != nil && len(c.Where.Keys) == 0 {
		return fmt.Errorf("where.keys is required")
	}
	if c.Enrich != nil && (len(c.Enrich.Keys) == 0 || len(c.Enrich.Labels) == 0) {
		return fmt.Errorf("enrich.keys and enrich.labels are required")
	}
	if e := c.Enrich; e != nil && ((e.Info == "") == (len(e.Sources) == 0)) {
		return fmt.Errorf("enrich requires exactly one of info or sources")
	}
	for _, ref := range c.Families() {
		if ref.Type != "" && !enumValid("FamilyRef.type", ref.Type) {
			return fmt.Errorf("unsupported metric type %q", ref.Type)
		}
	}
	return nil
}

func (c *Combine) validate() error {
	if c == nil {
		return nil
	}
	if len(c.Of) < 2 || len(c.Of) > 8 {
		return fmt.Errorf("combine needs 2–8 families")
	}
	if c.Op == "ratio" && len(c.Of) != 2 {
		return fmt.Errorf("ratio needs exactly two families")
	}
	if !enumValid("Combine.op", c.Op) {
		return fmt.Errorf("combine.op must be difference, ratio or sum")
	}
	if c.Denominator != "" && (c.Denominator != "positive" || c.Op != "ratio") {
		return fmt.Errorf("combine.denominator: positive applies to ratio only")
	}
	return nil
}

func (a *Aggregate) validate() error {
	if a == nil {
		return nil
	}
	if !enumValid("Aggregate.op", a.Op) {
		return fmt.Errorf("aggregate.op must be sum, avg, min, max or count")
	}
	if len(a.By) > 0 && len(a.Without) > 0 {
		return fmt.Errorf("aggregate takes by or without, not both")
	}
	return nil
}

// Validate checks dashboard invariants.
func (d *DashboardSpec) Validate() error {
	if err := ValidateSourceRefs(d.PrometheusRef, d.DataSourceRef); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, v := range d.Variables {
		if v.Label == "" {
			return fmt.Errorf("variable label is required")
		}
		if seen[v.Label] {
			return fmt.Errorf("variable %q is declared twice", v.Label)
		}
		seen[v.Label] = true
	}
	ids := map[string]bool{}
	var walk func(items []LayoutItem, depth int, repeated string, ids map[string]bool) error
	walk = func(items []LayoutItem, depth int, repeated string, ids map[string]bool) error {
		if len(items) > 64 {
			return fmt.Errorf("a layout level takes at most 64 items")
		}
		if depth > 4 {
			return fmt.Errorf("layout nesting is too deep")
		}
		for _, it := range items {
			if math.IsNaN(it.Weight) || math.IsInf(it.Weight, 0) || it.Weight < 0 {
				return fmt.Errorf("layout weight must be positive or omitted")
			}
			if it.Height < 0 {
				return fmt.Errorf("layout dimensions must be positive or omitted")
			}
			n := 0
			for _, set := range []bool{it.ChartRef != "", it.Chart != nil, it.Row != nil, it.Catalog != nil, it.Repeat != nil, it.Heading != ""} {
				if set {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("layout item %q needs exactly one of chartRef, chart, row, catalog, repeat or heading", it.ID)
			}
			if strings.Contains(it.PanelID(), "~") {
				return fmt.Errorf("layout ids must not contain ~ (reserved for repeated panels)")
			}
			if it.ChartRef != "" || it.Chart != nil || it.Repeat != nil {
				id := it.PanelID()
				if id == "" {
					return fmt.Errorf("inline charts and repeat layout items need an id")
				}
				if ids[id] {
					return fmt.Errorf("panel id %q is not unique; repeated charts need distinct explicit ids", id)
				}
				ids[id] = true
			}
			if it.Chart != nil {
				if err := it.Chart.Validate(); err != nil {
					return fmt.Errorf("panel %s: %w", it.ID, err)
				}
				for label := range it.Chart.Match {
					if seen[label] || label == repeated {
						return fmt.Errorf("panel %s pins label %q that variable %q also binds", it.ID, label, label)
					}
				}
			}
			if it.Row != nil {
				if err := walk(it.Row.Children, depth+1, repeated, ids); err != nil {
					return err
				}
			}
			if r := it.Repeat; r != nil {
				if repeated != "" {
					return fmt.Errorf("repeat blocks cannot be nested")
				}
				if !regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`).MatchString(r.By) || r.By == "job" || r.By == "__name__" || r.By == "le" {
					return fmt.Errorf("repeat.by must name a series label other than job, __name__ or le")
				}
				if r.Columns < 0 || r.Columns > 12 {
					return fmt.Errorf("repeat.columns must be between 1 and 12 or omitted")
				}
				if r.Source != nil && (r.Source.Job == "" || r.Source.Name == "") {
					return fmt.Errorf("repeat.source requires job and name")
				}
				if len(r.Stack) == 0 {
					return fmt.Errorf("repeat.stack must contain at least one item")
				}
				if err := walk(r.Stack, depth+1, r.By, map[string]bool{}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(d.Layout.Stack, 0, "", ids)
}
