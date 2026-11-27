package frame

import (
	"github.com/codemowers/anafarg/internal/presentation"
	"math"
	"sort"
	"strings"
)

type BarRow struct {
	Name               string
	Positive, Negative float64
	Missing            bool
}

// SnapshotRows uses the newest chart evaluation step, never the cumulative
// counters or a separately timed instant query. Both directions share units.
func (f *Frame) SnapshotRows() ([]BarRow, int64) {
	if f.Snapshot == nil {
		return nil, 0
	}
	latest := int64(0)
	for _, line := range f.Lines {
		for _, p := range line.Points {
			if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) && p.T <= f.End && p.T > latest {
				latest = p.T
			}
		}
	}
	byName := map[string]*BarRow{}
	for _, line := range f.Lines {
		if line.IsReference() {
			continue
		}
		parts := make([]string, len(f.Snapshot.By))
		for i, key := range f.Snapshot.By {
			parts[i] = line.Labels[key]
			if parts[i] == "" {
				parts[i] = "(" + key + " unavailable)"
			}
		}
		name := strings.Join(parts, " / ")
		row := byName[name]
		if row == nil {
			row = &BarRow{Name: name, Missing: true}
			byName[name] = row
		}
		for i := len(line.Points) - 1; i >= 0; i-- {
			p := line.Points[i]
			if p.T != latest || (f.Step > 0 && p.T < f.End-2*f.Step) || math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				continue
			}
			row.Missing = false
			if line.Mirrored() {
				row.Negative += math.Abs(p.V)
			} else {
				row.Positive += math.Abs(p.V)
			}
			break
		}
	}
	rows := make([]BarRow, 0, len(byName))
	for _, row := range byName {
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i].Positive+rows[i].Negative, rows[j].Positive+rows[j].Negative
		if a == b {
			return rows[i].Name < rows[j].Name
		}
		return a > b
	})
	return rows, latest
}

// DirectionTotals pools entity series into one history per direction while
// keeping the original lines available for node snapshots and detail splits.
func (f *Frame) DirectionTotals() []Line {
	if f.Snapshot == nil {
		return nil
	}
	var result []Line
	for _, mirror := range []bool{false, true} {
		sums := map[int64]float64{}
		for _, line := range f.Lines {
			if line.Mirrored() != mirror || line.IsReference() {
				continue
			}
			for _, p := range line.Points {
				if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
					sums[p.T] += p.V
				}
			}
		}
		if len(sums) == 0 {
			continue
		}
		name, palette, role := f.Snapshot.Positive, "cold", presentation.Receive
		if mirror {
			name, palette, role = f.Snapshot.Negative, "warm", presentation.Transmit
		}
		line := Line{Key: "direction:" + name, Name: name, Color: PaletteColor(palette, "total"), Role: role}
		for t, v := range sums {
			line.Points = append(line.Points, Point{T: t, V: v})
		}
		sort.Slice(line.Points, func(i, j int) bool { return line.Points[i].T < line.Points[j].T })
		result = append(result, line)
	}
	return result
}
