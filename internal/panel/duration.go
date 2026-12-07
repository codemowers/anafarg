package panel

import (
	"math"
	"sort"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
)

func buildDurations(in *Input, f *frame.Frame) {
	mapping := map[float64]v1alpha1.DurationValue{}
	states := &frame.States{Label: "value"}
	for _, value := range in.Spec.Duration.Values {
		mapping[value.Value] = value
		color := value.Color
		if color == "" {
			color = stateColor(value.Label)
		}
		states.Defs = append(states.Defs, frame.StateDef{Name: value.Label, Color: color})
	}
	for _, result := range in.Results {
		sets := make([]map[string]string, len(result))
		for i, s := range result {
			sets[i] = s.Labels
		}
		f.Warnings = append(f.Warnings, enrich(in.Plan.Enrich, in.Info, sets)...)
		titles := names(sets, in.Job, in.Spec.Legend, f.Title)
		for i, series := range result {
			row := frame.StateRow{Name: titles[i], Labels: series.Labels, Current: "No matching value"}
			for _, point := range series.Points {
				if math.IsNaN(point.V) || math.IsInf(point.V, 0) {
					continue
				}
				value, ok := mapping[point.V]
				if !ok {
					row.Current = "No matching value"
					continue
				}
				row.Current = value.Label
				from, to := max(f.Start, point.T), min(f.End, point.T+in.Step.Milliseconds())
				if from >= to {
					continue
				}
				if n := len(row.Segments); n > 0 && row.Segments[n-1].State == value.Label && row.Segments[n-1].To == from {
					row.Segments[n-1].To = to
				} else {
					row.Segments = append(row.Segments, frame.Segment{From: from, To: to, State: value.Label})
				}
			}
			states.Rows = append(states.Rows, row)
		}
	}
	// An explicit state order puts failures first; never rank away low values.
	order := map[string]int{}
	for i, label := range in.Spec.StateOrder {
		order[label] = i + 1
	}
	sort.SliceStable(states.Rows, func(i, j int) bool {
		a, b := order[states.Rows[i].Current], order[states.Rows[j].Current]
		if a == 0 {
			a = len(order) + 1
		}
		if b == 0 {
			b = len(order) + 1
		}
		if a != b {
			return a < b
		}
		return states.Rows[i].Name < states.Rows[j].Name
	})
	f.Kind, f.Unit, f.PerSecond, f.States = catalog.KindState, "", false, states
}
