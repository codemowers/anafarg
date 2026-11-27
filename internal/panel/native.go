package panel

import (
	"fmt"
	"math"
	"sort"

	"github.com/codemowers/anafarg/internal/frame"
)

// MaxHeatmapRows bounds heatmap rows; adjacent rows merge exactly beyond it.
const MaxHeatmapRows = 48

type interval struct{ lo, hi float64 }

// buildNativeHeatmap turns native histogram rate samples into a heatmap.
//
// Bucket counts are already per-interval rates. When every sample uses the
// same bucket layout (the normal case) rows are those buckets exactly. A
// schema change within the range produces overlapping intervals; then the
// union of boundaries forms elementary rows and each bucket's rate is spread
// over the rows it covers in proportion to their log width (linear width
// for intervals touching zero), with a warning that the view is
// approximate. Rows beyond MaxHeatmapRows merge pairwise, which preserves
// mass exactly.
func buildNativeHeatmap(in *Input, f *frame.Frame) {
	byTime := map[int64]map[interval]float64{}
	groups := map[string]bool{}
	for _, result := range in.Results {
		for _, s := range result {
			groups[s.Labels.Key()] = true
			for _, h := range s.Histograms {
				m := byTime[h.T]
				if m == nil {
					m = map[interval]float64{}
					byTime[h.T] = m
				}
				for _, b := range h.Buckets {
					m[interval{b.Lower, b.Upper}] += b.Count
				}
			}
		}
	}
	if len(groups) > 1 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d histogram groups summed into one heatmap", len(groups)))
	}
	all := map[interval]bool{}
	var times []int64
	for t, m := range byTime {
		times = append(times, t)
		for iv := range m {
			all[iv] = true
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	var ivs []interval
	for iv := range all {
		ivs = append(ivs, iv)
	}
	sort.Slice(ivs, func(i, j int) bool {
		if ivs[i].lo != ivs[j].lo {
			return ivs[i].lo < ivs[j].lo
		}
		return ivs[i].hi < ivs[j].hi
	})
	disjoint := true
	for i := 1; i < len(ivs); i++ {
		if ivs[i].lo < ivs[i-1].hi {
			disjoint = false
		}
	}
	// Rows: the buckets themselves, or elementary intervals of all bounds.
	var rows []interval
	if disjoint {
		rows = ivs
	} else {
		f.Warnings = append(f.Warnings, "bucket layout changed within the range; rates are rebinned approximately")
		bset := map[float64]bool{}
		for _, iv := range ivs {
			bset[iv.lo], bset[iv.hi] = true, true
		}
		var bounds []float64
		for b := range bset {
			bounds = append(bounds, b)
		}
		sort.Float64s(bounds)
		for i := 1; i < len(bounds); i++ {
			rows = append(rows, interval{bounds[i-1], bounds[i]})
		}
	}
	width := func(iv interval) float64 {
		if iv.lo > 0 && iv.hi > 0 && !math.IsInf(iv.hi, 1) {
			return math.Log(iv.hi / iv.lo)
		}
		if iv.lo < 0 && iv.hi < 0 && !math.IsInf(iv.lo, -1) {
			return math.Log(iv.lo / iv.hi)
		}
		return iv.hi - iv.lo
	}
	rates := make([][]float64, len(times))
	for ti, t := range times {
		row := make([]float64, len(rows))
		for iv, v := range byTime[t] {
			if disjoint {
				row[sort.Search(len(rows), func(i int) bool { return rows[i].lo >= iv.lo })] += v
				continue
			}
			total := width(iv)
			for ri, r := range rows {
				if r.lo >= iv.lo && r.hi <= iv.hi {
					share := 1.0
					if total > 0 && !math.IsInf(total, 0) {
						share = width(r) / total
					}
					row[ri] += v * share
				}
			}
		}
		rates[ti] = row
	}
	// Merge adjacent rows until readable; sums keep the mass exact.
	originalBuckets := len(rows)
	for len(rows) > MaxHeatmapRows {
		var merged []interval
		for i := 0; i < len(rows); i += 2 {
			if i+1 < len(rows) {
				merged = append(merged, interval{rows[i].lo, rows[i+1].hi})
			} else {
				merged = append(merged, rows[i])
			}
		}
		for ti, row := range rates {
			var m []float64
			for i := 0; i < len(row); i += 2 {
				v := row[i]
				if i+1 < len(row) {
					v += row[i+1]
				}
				m = append(m, v)
			}
			rates[ti] = m
		}
		rows = merged
	}
	h := &frame.Heatmap{Times: times, Rates: rates, BoundUnit: f.Unit, OriginalBuckets: originalBuckets}
	if originalBuckets > len(rows) {
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d native histogram buckets merged into %d display rows; observation counts preserved", originalBuckets, len(rows)))
	}
	if len(rows) > 0 {
		h.Lower = rows[0].lo
	}
	for _, r := range rows {
		h.Bounds = append(h.Bounds, r.hi)
	}
	if n := len(h.Bounds); n > 0 && math.IsInf(h.Bounds[n-1], 1) {
		h.Bounds, h.Overflow = h.Bounds[:n-1], true
	}
	f.Heatmap = h
	f.Unit, f.PerSecond = "observations", true
}
