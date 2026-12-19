package panel

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/presentation"
	"github.com/codemowers/anafarg/internal/prom"
	"math"
	"strings"
	"time"
)

// DefaultLineLimit bounds lines when a chart has no explicit top.
const DefaultLineLimit = 12

// Style carries dashboard-level presentation.
type Style struct {
	ColorBy []string
	Colors  map[string]map[string]string
}

// Input is everything Build needs.
type Input struct {
	ID      string
	Spec    *v1alpha1.ChartSpec
	Plan    *compile.Plan
	Results [][]prom.Series
	Runtime RuntimeMetadata
	Info    []prom.Series
	Style   Style
	// Job is the catalog entry of the chart's first family, if known.
	Job   *catalog.Job
	Start time.Time
	End   time.Time
	Step  time.Duration
	Now   time.Time
}

// IsTimeRate reports a rate of a _seconds_total counter without an
// explicit unit override.
func IsTimeRate(p *compile.Plan, spec *v1alpha1.ChartSpec) bool {
	return p.Kind == catalog.KindRate && spec.Unit == "" && spec.View != "cumulative" &&
		p.Family != nil && strings.HasSuffix(p.Family.Name, "_seconds_total")
}

// Build creates the frame.
func Build(in *Input) *frame.Frame {
	// Normalized frames own their labels independently of both the input and
	// cache. Canonical source identity is established before names or keys.
	owned := *in
	owned.Results = make([][]prom.Series, len(in.Results))
	for i, result := range in.Results {
		sets := make([]map[string]string, len(result))
		for j, s := range result {
			sets[j] = s.Labels
		}
		normalized := labelpolicy.Normalize(labelSource(in.Job), sets)
		owned.Results[i] = append([]prom.Series(nil), result...)
		for j := range owned.Results[i] {
			owned.Results[i][j].Labels = normalized[j]
		}
	}
	in = &owned

	p := in.Plan
	f := &frame.Frame{
		TimeAxis:       in.Spec.TimeAxis,
		ExplicitLegend: len(in.Spec.Legend) > 0,
		ID:             in.ID, Title: p.Title, Kind: p.Kind, Unit: p.Unit, ReferenceView: in.Spec.ReferenceView, Details: in.Spec.Details, ReferenceRevealAt: presentation.DefaultReferenceRevealAt,
		PerSecond: p.Kind == catalog.KindRate && p.Unit != "ratio" && in.Spec.View != "cumulative",
		Start:     in.Start.UnixMilli(), End: in.End.UnixMilli(), Step: in.Step.Milliseconds(),
		Stack: in.Spec.Stack || in.Spec.Render == "area", Min: in.Spec.Min, Max: in.Spec.Max,
		Unfiltered: p.Unfiltered, Warnings: append([]string{}, p.Warnings...),
		EvaluatedAt: in.Now.UnixMilli(),
	}
	f.Description = strings.TrimSpace(in.Spec.Description)
	if f.Description == "" && p.Family != nil {
		f.Description = strings.TrimSpace(p.Family.Help)
		// A title taken from HELP must not be repeated beneath itself.
		if strings.TrimSpace(in.Spec.Title) == "" && p.Family.Title != "" && p.Title == p.Family.Title && p.Family.Detail != "" {
			f.Description = p.Family.Detail
		}
	}
	f.Bands = append([]v1alpha1.Band(nil), in.Spec.Bands...)
	if len(f.Bands) == 0 && p.Family != nil {
		f.Bands = defaultBands(p.Family.Name, p.Unit)
	}
	if in.Spec.ReferenceRevealAt != nil {
		f.ReferenceRevealAt = *in.Spec.ReferenceRevealAt
	}
	if p.Enrich != nil {
		f.JoinKeys = append([]string{}, p.Enrich.Keys...)
		if in.Spec.Aggregate != nil {
			for _, label := range in.Spec.Aggregate.By {
				found := false
				for _, key := range f.JoinKeys {
					if key == label {
						found = true
						break
					}
				}
				if !found {
					f.JoinKeys = append(f.JoinKeys, label)
				}
			}
		}
	}
	if p.Age {
		f.Age, f.Unit = true, "seconds"
	} else if p.Family != nil && p.Family.Timestamp && in.Spec.Render != "countdown" {
		f.Timestamp = true
	}
	for _, t := range in.Spec.Thresholds {
		f.Thresholds = append(f.Thresholds, frame.Threshold{Value: t.Value, Color: t.Color, Label: t.Label})
	}
	// Counted seconds of time per second is a utilisation (CPU, I/O time),
	// shown as a percentage. Other second rates keep "(1m 30s)/s".
	if IsTimeRate(p, in.Spec) {
		f.Unit, f.PerSecond = "ratio", false
	}
	switch {
	case p.Kind == compile.KindMeters:
		buildMeters(in, f)
	case in.Spec.Render == "duration":
		buildDurations(in, f)
	case in.Spec.Render == "countdown":
		buildLines(in, f)
		f.Kind = "countdown"
	case p.Instant:
		buildTable(in, f)
	case p.Kind == catalog.KindHeatmap:
		buildHeatmap(in, f)
	case p.Family != nil && (((p.Family.Runtime || p.Family.Activity) && !p.Age) || in.Spec.Render == "runtime"):
		buildTimestampIntervals(in, f)
	case p.Kind == catalog.KindState && (in.Spec.Render == "line" || in.Spec.Render == "area"):
		buildLines(in, f)
		f.Kind = catalog.KindLine
	case p.Kind == catalog.KindState:
		buildStates(in, f)
	default:
		buildLines(in, f)
	}
	if in.Spec.Snapshot != nil && f.Lines != nil {
		f.Snapshot = &frame.Snapshot{By: in.Spec.Snapshot.By, Positive: "Receive / read", Negative: "Transmit / write"}
		for _, q := range in.Plan.Queries {
			if q.Role.Mirrored() {
				f.Snapshot.Negative = q.Legend
			} else {
				f.Snapshot.Positive = q.Legend
			}
		}
	}
	if f.Snapshot != nil {
		rows, _ := f.SnapshotRows()
		for _, row := range rows {
			f.Snapshot.Scale = math.Max(f.Snapshot.Scale, math.Max(row.Positive, row.Negative))
		}
	}
	applyRendering(in, f)
	f.OrderStack()
	f.NoMatch = len(in.Results) > 0
	for _, r := range in.Results {
		if len(r) > 0 {
			f.NoMatch = false
		}
	}
	if f.Lines != nil && f.Kind != catalog.KindState {
		f.Smooth = f.Kind == catalog.KindRate
		if in.Spec.Smooth != nil {
			f.Smooth = *in.Spec.Smooth
		}
	}
	f.Encode()
	return f
}
