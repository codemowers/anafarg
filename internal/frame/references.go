package frame

import (
	"math"
	"sort"
	"strconv"
)

// ReferenceTotals overlays one capacity/request line per source query on a
// stack. Raw per-entity references stay available for detail grouping, where
// the sum is rebuilt from that group's entities.
func (f *Frame) ReferenceTotals() []Line {
	if !f.Stack {
		return nil
	}
	type reference struct {
		line     Line
		original Line
		count    int
		sums     map[int64]float64
	}
	refs := map[int]*reference{}
	var order []int
	var lines []Line
	for _, line := range f.Lines {
		if !line.IsReference() {
			lines = append(lines, line)
			continue
		}
		key := line.Source
		r := refs[key]
		if r == nil {
			pooled := line
			pooled.Key = "reference:" + strconv.Itoa(key)
			pooled.Name = line.BaseName
			pooled.Labels, pooled.Points = nil, nil
			r = &reference{line: pooled, original: line, sums: map[int64]float64{}}
			refs[key] = r
			order = append(order, key)
		}
		r.count++
		for _, p := range line.Points {
			if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
				r.sums[p.T] += p.V
			}
		}
	}
	if len(refs) == 0 {
		return nil
	}
	for _, key := range order {
		r := refs[key]
		if r.count == 1 {
			lines = append(lines, r.original)
			continue
		}
		for t, v := range r.sums {
			r.line.Points = append(r.line.Points, Point{T: t, V: v})
		}
		sort.Slice(r.line.Points, func(i, j int) bool { return r.line.Points[i].T < r.line.Points[j].T })
		lines = append(lines, r.line)
	}
	return lines
}
