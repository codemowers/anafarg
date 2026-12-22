// Package frame is the normalized chart data shared by the server, the SVG
// and raster renderers, the browser and the framebuffer helper. It is the
// JSON contract of the display API.
package frame

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/presentation"
	"hash/fnv"
	"math"
	"slices"
	"strings"
)

// Point is one sample; T is milliseconds since the epoch.
type Point struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

type Line struct {
	Role      presentation.Role `json:"role,omitempty"`
	Source    int               `json:"source"`
	BaseName  string            `json:"baseName,omitempty"`
	Synthetic string            `json:"synthetic,omitempty"`
	Fill      bool              `json:"fill,omitempty"`
	Key       string            `json:"key"`
	Name      string            `json:"name"`
	Labels    map[string]string `json:"labels,omitempty"`
	// GroupBy lists the chart's grouping labels, unless a heading names them.
	GroupBy []string `json:"groupBy,omitempty"`
	Color   string   `json:"color"`
	Dashed  bool     `json:"dashed,omitempty"`
	Points  []Point  `json:"points"`
}

func (l Line) IsReference() bool { return l.Role.Reference() }

// Group joins the values of the labels the chart groups by.
func (l Line) Group() string {
	var parts []string
	for _, label := range l.GroupBy {
		if v := l.Labels[label]; v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

// HideGroups drops grouping labels that a subsection heading already names.
// Lines are copied, since selections may share them with other frames.
func (f *Frame) HideGroups(headed []string) {
	lines := append([]Line(nil), f.Lines...)
	for i := range lines {
		var kept []string
		for _, label := range lines[i].GroupBy {
			if !slices.Contains(headed, label) {
				kept = append(kept, label)
			}
		}
		lines[i].GroupBy = kept
	}
	f.Lines = lines
	f.ResolvePresentation()
}

func (l Line) Mirrored() bool { return l.Role.Mirrored() }

// Last returns the last finite value.
func (l *Line) Last() (float64, bool) {
	for i := len(l.Points) - 1; i >= 0; i-- {
		if !math.IsNaN(l.Points[i].V) && !math.IsInf(l.Points[i].V, 0) {
			return l.Points[i].V, true
		}
	}
	return 0, false
}

// Heatmap holds interval observation rates. Bounds are upper bounds; the
// first interval starts at Lower. Rates is indexed [time][bucket]; the last
// bucket is the +Inf overflow when Overflow is set.
type Heatmap struct {
	LabelSets       []map[string]string `json:"labelSets,omitempty"`
	Underflow       bool                `json:"underflow,omitempty"`
	OriginalBuckets int                 `json:"originalBuckets,omitempty"`
	Lower           float64             `json:"lower"`
	Bounds          []float64           `json:"bounds"`
	Overflow        bool                `json:"overflow"`
	Times           []int64             `json:"times"`
	Rates           [][]float64         `json:"rates"`
	// BoundUnit is the unit of observation values (seconds, bytes).
	BoundUnit string `json:"boundUnit,omitempty"`
}

// PodEpoch identifies one Kubernetes Pod incarnation, independently of its name.
type PodEpoch struct {
	Namespace  string `json:"namespace,omitempty"`
	Pod        string `json:"pod"`
	UID        string `json:"uid,omitempty"`
	Node       string `json:"node,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Controller string `json:"controller,omitempty"`
	ReplicaSet string `json:"replicaSet,omitempty"`
	Created    int64  `json:"created,omitempty"`
}

type Segment struct {
	Epoch *PodEpoch `json:"epoch,omitempty"`
	From  int64     `json:"from"`
	To    int64     `json:"to"`
	State string    `json:"state"`
	// Since is the original boot/start timestamp in epoch milliseconds.
	Since int64  `json:"since,omitempty"`
	Color string `json:"color,omitempty"`
}

type StateRow struct {
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels,omitempty"`
	Segments []Segment         `json:"segments"`
	Current  string            `json:"current,omitempty"`
}

type StateDef struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type States struct {
	Label   string     `json:"label,omitempty"`
	Runtime bool       `json:"runtime,omitempty"`
	Rows    []StateRow `json:"rows"`
	Defs    []StateDef `json:"defs"`
}

type Table struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// MeterCell is one used-of-capacity value.
type MeterCell struct {
	CapacityStatus string  `json:"capacityStatus,omitempty"`
	Unit           string  `json:"unit,omitempty"`
	Used           float64 `json:"used"`
	Capacity       float64 `json:"capacity"`
	Ratio          float64 `json:"ratio"`
	Text           string  `json:"text"`
	Missing        bool    `json:"missing,omitempty"`
}

type MeterRow struct {
	Labels   []string    `json:"labels"`
	Cells    []MeterCell `json:"cells"`
	Fullness float64     `json:"fullness"`
}

// Meters is a table of used/capacity bars, fullest first.
type ColorStop struct {
	Value float64 `json:"value"`
	Color string  `json:"color"`
}

type Meters struct {
	Labels     []string    `json:"labels,omitempty"`
	ColorScale []ColorStop `json:"colorScale,omitempty"`
	Columns    []string    `json:"columns"`
	Titles     []string    `json:"titles"`
	Rows       []MeterRow  `json:"rows"`
}

type Threshold struct {
	Value float64 `json:"value"`
	Color string  `json:"color,omitempty"`
	Label string  `json:"label,omitempty"`
}

// Error kinds.
const (
	ErrForbidden   = "forbidden"
	ErrConfig      = "config"
	ErrUpstream    = "upstream"
	ErrLimit       = "limit"
	ErrOutOfScope  = "scope"
	ErrUnavailable = "unavailable"
	ErrInput       = "input"
)

type Error struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// Frame is one rendered chart's data.
type Snapshot struct {
	Scale    float64  `json:"scale,omitempty"`
	By       []string `json:"by"`
	Positive string   `json:"positive"`
	Negative string   `json:"negative"`
}

type QueryLink struct {
	Title string `json:"title"`
	Expr  string `json:"expr"`
}

type NoData struct {
	SelectedStart int64  `json:"selectedStart"`
	SelectedEnd   int64  `json:"selectedEnd"`
	MaxLookback   int64  `json:"maxLookback"`
	LastAvailable int64  `json:"lastAvailable,omitempty"`
	Message       string `json:"message,omitempty"`
}

// Recording identifies finite source bounds independently of the selected viewport.
type Recording struct {
	Dataset string `json:"dataset"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
}

type Frame struct {
	Recording             *Recording           `json:"recording,omitempty"`
	Geo                   *Geo                 `json:"geo,omitempty"`
	TimeAxis              string               `json:"timeAxis,omitempty"`
	NoData                *NoData              `json:"noData,omitempty"`
	Details               *presentation.Detail `json:"details,omitempty"`
	ReferenceRevealAt     float64              `json:"referenceRevealAt,omitempty"`
	ReferenceView         string               `json:"referenceView,omitempty"`
	ExplicitLegend        bool                 `json:"explicitLegend,omitempty"`
	InstanceURLs          map[string]string    `json:"instanceURLs,omitempty"`
	PrometheusExternalURL string               `json:"prometheusExternalURL,omitempty"`
	Queries               []QueryLink          `json:"queries,omitempty"`
	History               []Line               `json:"-"`
	Display               []DisplayLine        `json:"display,omitempty"`
	Snapshot              *Snapshot            `json:"snapshot,omitempty"`
	ID                    string               `json:"id,omitempty"`
	Description           string               `json:"description,omitempty"`
	Bands                 []v1alpha1.Band      `json:"bands,omitempty"`
	Title                 string               `json:"title"`
	Kind                  string               `json:"kind"`
	Unit                  string               `json:"unit,omitempty"`
	PerSecond             bool                 `json:"perSecond,omitempty"`
	Timestamp             bool                 `json:"timestamp,omitempty"`
	// Age marks values that are seconds since an event (a timestamp gauge
	// converted at each sample): durations on the axis, "… ago" elsewhere.
	Age bool `json:"age,omitempty"`
	// Smooth draws lines averaged over a few minutes as monotone curves;
	// values in legends, tooltips and summaries stay raw.
	Smooth      bool        `json:"smooth,omitempty"`
	Start       int64       `json:"start"`
	End         int64       `json:"end"`
	Step        int64       `json:"step"`
	Stack       bool        `json:"stack,omitempty"`
	Lines       []Line      `json:"lines,omitempty"`
	Heatmap     *Heatmap    `json:"heatmap,omitempty"`
	States      *States     `json:"states,omitempty"`
	Table       *Table      `json:"table,omitempty"`
	Meters      *Meters     `json:"meters,omitempty"`
	Thresholds  []Threshold `json:"thresholds,omitempty"`
	Min         *float64    `json:"min,omitempty"`
	Max         *float64    `json:"max,omitempty"`
	JoinKeys    []string    `json:"joinKeys,omitempty"`
	Unfiltered  []string    `json:"unfiltered,omitempty"`
	Scoped      bool        `json:"scoped,omitempty"`
	Limited     string      `json:"limited,omitempty"`
	Warnings    []string    `json:"warnings,omitempty"`
	Error       *Error      `json:"error,omitempty"`
	EvaluatedAt int64       `json:"evaluatedAt"`
	Stale       bool        `json:"stale,omitempty"`
	// NoMatch: no query matched any series on this Prometheus, e.g. a chart
	// of spinning disks on a cluster without any. Dashboards collapse the
	// panel to its title line, so one set of resources fits every cluster.
	NoMatch bool `json:"noMatch,omitempty"`
}

// Series colors come from a hue wheel in OKLCH, a perceptually uniform
// space, so all hues are equally strong and read on light and dark
// backgrounds. The i-th color's hue is
//
//	hue(i) = 145° + 120°·m(i mod 3) + 120°·vdc(⌊i/3⌋)
//
// with m = (0, 2, 1) and vdc the van der Corput sequence 0, ½, ¼, ¾, ⅛, …
// (the bits of n reversed after the binary point). The first three are a
// triad: green, red, blue. Every further triad falls in the middle of the
// gaps left so far, the step halving each time around (60°, 30°, 15°, …),
// so N colors are never closer than about 120°/N.
const (
	wheelStartDeg = 145 // green
	wheelLight    = 0.68
	wheelChroma   = 0.15
	// HashSlots is how many colors colorBy hashes into: the first 12 are
	// at least 30° apart, so two entities differ clearly or not at all.
	HashSlots = 12
)

// vdc is the base-2 van der Corput sequence: n with its bits reversed
// after the binary point.
func vdc(n int) float64 {
	v, f := 0.0, 0.5
	for ; n > 0; n >>= 1 {
		if n&1 == 1 {
			v += f
		}
		f /= 2
	}
	return v
}

// WheelHue returns the hue of the i-th color in degrees.
func WheelHue(i int) float64 {
	member := [3]float64{0, 2, 1}[i%3]
	return math.Mod(wheelStartDeg+120*member+120*vdc(i/3), 360)
}

// wheelColor brightens hues near yellow, which otherwise turn olive at the
// shared lightness.
func wheelColor(hue float64) string {
	d := math.Abs(math.Mod(hue-100+540, 360) - 180)
	return OKLCH(wheelLight+0.15*math.Max(0, 1-d/45), wheelChroma, hue)
}

// HashColor maps a value to one of the first HashSlots colors, so the same
// entity, such as a node, has the same color in every chart and output.
func HashColor(value string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(value))
	return wheelColor(WheelHue(int(h.Sum32() % HashSlots)))
}

// IndexColor is the i-th color of a chart without a color key.
func IndexColor(i int) string {
	return wheelColor(WheelHue(i))
}

// OKLCH converts lightness (0–1), chroma and hue (degrees) to an sRGB hex
// color, reducing chroma until it fits the sRGB gamut.
func OKLCH(l, c, hueDeg float64) string {
	for ; c >= 0; c -= 0.005 {
		r, g, b, ok := oklchToSRGB(l, c, hueDeg)
		if ok || c < 0.005 {
			return fmt.Sprintf("#%02x%02x%02x", r, g, b)
		}
	}
	return "#888888"
}

func oklchToSRGB(l, c, hueDeg float64) (uint8, uint8, uint8, bool) {
	h := hueDeg * math.Pi / 180
	a, b := c*math.Cos(h), c*math.Sin(h)
	l_ := l + 0.3963377774*a + 0.2158037573*b
	m_ := l - 0.1055613458*a - 0.0638541728*b
	s_ := l - 0.0894841775*a - 1.2914855480*b
	l3, m3, s3 := l_*l_*l_, m_*m_*m_, s_*s_*s_
	lin := [3]float64{
		+4.0767416621*l3 - 3.3077115913*m3 + 0.2309699292*s3,
		-1.2684380046*l3 + 2.6097574011*m3 - 0.3413193965*s3,
		-0.0041960863*l3 - 0.7034186147*m3 + 1.7076147010*s3,
	}
	var out [3]uint8
	ok := true
	for i, v := range lin {
		if v < -1e-4 || v > 1+1e-4 {
			ok = false
		}
		v = math.Max(0, math.Min(1, v))
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		out[i] = uint8(math.Round(v * 255))
	}
	return out[0], out[1], out[2], ok
}

// Encode replaces non-finite values, which JSON cannot carry, with gaps.
func (f *Frame) Encode() {
	for i := range f.Lines {
		pts := f.Lines[i].Points[:0]
		for _, p := range f.Lines[i].Points {
			if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
				pts = append(pts, p)
			}
		}
		f.Lines[i].Points = pts
	}
	if f.Heatmap != nil {
		for _, row := range f.Heatmap.Rates {
			for j, v := range row {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					row[j] = -1
				}
			}
		}
	}
	f.ResolvePresentation()
}

// PaletteColor keeps entity shades within a directional color family.
func PaletteColor(palette, entity string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(entity))
	fraction := float64(h.Sum32()%1024) / 1023
	hue := 190 + 65*fraction
	if palette == "warm" {
		hue = 25 + 50*fraction
	}
	return OKLCH(0.72+0.10*fraction, 0.13, hue)
}
