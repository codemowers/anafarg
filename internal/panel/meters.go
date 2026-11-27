package panel

import (
	"fmt"
	"math"
	"sort"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/units"
)

// buildMeters joins used (or free) and capacity per entity, one cell per
// meter, and sorts entities by their fullest meter, like Driftmower's
// volume table (space and inodes, fullest first).
func buildMeters(in *Input, f *frame.Frame) {
	spec := in.Spec
	n := len(spec.Meters)
	type values struct{ used, free, capacity map[string]float64 }
	per := make([]values, n)
	for i := range per {
		per[i] = values{map[string]float64{}, map[string]float64{}, map[string]float64{}}
	}
	meterUnits := make([]string, n)
	labelsByKey := map[string]prom.Labels{}
	var order []string
	for qi, result := range in.Results {
		q := in.Plan.Queries[qi]
		meterUnits[q.Meter] = q.Unit
		for _, s := range result {
			if len(s.Points) == 0 {
				continue
			}
			k := s.Labels.Key()
			if _, ok := labelsByKey[k]; !ok {
				labelsByKey[k] = s.Labels
				order = append(order, k)
			}
			v := s.Points[len(s.Points)-1].V
			switch q.MeterPart {
			case "used":
				per[q.Meter].used[k] = v
			case "free":
				per[q.Meter].free[k] = v
			case "capacity":
				per[q.Meter].capacity[k] = v
			}
		}
	}
	m := &frame.Meters{}
	for _, stop := range spec.ColorScale {
		m.ColorScale = append(m.ColorScale, frame.ColorStop{Value: stop.Value, Color: stop.Color})
	}
	var cols []string
	if len(spec.Columns) > 0 {
		for _, c := range spec.Columns {
			if c.Label == "value" {
				continue
			}
			cols = append(cols, c.Label)
			title := c.Title
			if title == "" {
				title = c.Label
			}
			m.Columns = append(m.Columns, title)
		}
	} else {
		cols = spec.Aggregate.By
		m.Columns = append(m.Columns, cols...)
	}
	m.Labels = cols
	for _, mt := range spec.Meters {
		m.Titles = append(m.Titles, mt.Title)
	}
	for _, k := range order {
		row := frame.MeterRow{Fullness: -1}
		for _, c := range cols {
			row.Labels = append(row.Labels, labelsByKey[k][c])
		}
		for i := range spec.Meters {
			capacity, okCap := per[i].capacity[k]
			used, okUsed := per[i].used[k]
			if free, ok := per[i].free[k]; ok && !okUsed {
				used, okUsed = capacity-free, okCap
			}
			cell := frame.MeterCell{Used: used, Capacity: capacity, Unit: meterUnits[i]}
			if okUsed && !math.IsNaN(used) && !math.IsInf(used, 0) && (!okCap || capacity <= 0) {
				cell.CapacityStatus = "capacity unavailable"
				if okCap && capacity == 0 {
					cell.CapacityStatus = "unlimited"
				}
				cell.Text = units.Format(used, meterUnits[i], false) + " / " + cell.CapacityStatus
				row.Cells = append(row.Cells, cell)
				continue
			}
			if !okCap || !okUsed || capacity <= 0 || math.IsNaN(used) || math.IsInf(used, 0) {
				cell.Missing = true
				row.Cells = append(row.Cells, cell)
				continue
			}
			cell.Ratio = used / capacity
			cell.Text = units.Format(used, meterUnits[i], false) + " / " + units.Format(capacity, meterUnits[i], false)
			row.Fullness = math.Max(row.Fullness, cell.Ratio)
			row.Cells = append(row.Cells, cell)
		}
		m.Rows = append(m.Rows, row)
	}
	sort.SliceStable(m.Rows, func(a, b int) bool { return m.Rows[a].Fullness > m.Rows[b].Fullness })
	limit := 50
	if spec.Top != nil {
		limit = spec.Top.Count
	}
	if len(m.Rows) > limit {
		f.Limited = fmt.Sprintf("fullest %d of %d", limit, len(m.Rows))
		m.Rows = m.Rows[:limit]
	}
	f.Kind, f.Meters = "meters", m
}
