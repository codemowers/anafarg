package panel

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/frame"
	"math"
	"sort"
	"strconv"
)

func buildHeatmap(in *Input, f *frame.Frame) {
	defer func() {
		if f.Heatmap == nil {
			return
		}
		seen := map[string]bool{}
		for _, result := range in.Results {
			for _, sample := range result {
				labels := sample.Labels.Clone()
				delete(labels, "le")
				delete(labels, "__name__")
				if !seen[labels.Key()] {
					seen[labels.Key()] = true
					f.Heatmap.LabelSets = append(f.Heatmap.LabelSets, labels)
				}
			}
		}
		f.Warnings = append(f.Warnings, enrich(in.Plan.Enrich, in.Info, f.Heatmap.LabelSets)...)
	}()

	for _, result := range in.Results {
		for _, s := range result {
			if len(s.Histograms) > 0 {
				buildNativeHeatmap(in, f)
				return
			}
		}
	}
	buildClassicHeatmap(in, f)
}

func buildClassicHeatmap(in *Input, f *frame.Frame) {
	type bucket struct {
		le     float64
		points map[int64]float64
	}
	byLe := map[float64]*bucket{}
	times := map[int64]bool{}
	groups := map[string]bool{}
	for _, result := range in.Results {
		for _, s := range result {
			le, err := strconv.ParseFloat(s.Labels["le"], 64)
			if err != nil {
				continue
			}
			g := s.Labels.Clone()
			delete(g, "le")
			groups[g.Key()] = true
			b := byLe[le]
			if b == nil {
				b = &bucket{le: le, points: map[int64]float64{}}
				byLe[le] = b
			}
			for _, p := range s.Points {
				b.points[p.T] += p.V
				times[p.T] = true
			}
		}
	}
	if len(groups) > 1 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d histogram groups summed into one heatmap", len(groups)))
	}
	var bs []*bucket
	for _, b := range byLe {
		bs = append(bs, b)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].le < bs[j].le })
	var ts []int64
	for t := range times {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	h := &frame.Heatmap{Times: ts, BoundUnit: f.Unit}
	for _, b := range bs {
		if math.IsInf(b.le, 1) {
			h.Overflow = true
		} else {
			h.Bounds = append(h.Bounds, b.le)
		}
	}
	// Classic histograms with nonpositive first bounds have an open lower
	// bucket, not the zero lower edge used for nonnegative observations.
	if len(h.Bounds) > 0 && h.Bounds[0] <= 0 {
		h.Underflow = true
		h.Lower = h.Bounds[0]
	}
	nonmono := 0
	for _, t := range ts {
		row := make([]float64, len(bs))
		prev := 0.0
		prevValid := true
		for i, b := range bs {
			c, ok := b.points[t]
			valid := ok && !math.IsNaN(c) && !math.IsInf(c, 0)
			if !valid || !prevValid {
				row[i] = math.NaN()
				prev, prevValid = c, valid
				continue
			}
			d := c - prev
			if d < 0 {
				if d < -1e-9*math.Max(1, math.Abs(c)) {
					nonmono++
				}
				d = 0
			}
			row[i] = d
			prev = c
		}
		h.Rates = append(h.Rates, row)
	}
	if nonmono > 0 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d non-monotonic bucket samples clamped", nonmono))
	}
	f.Heatmap = h
	f.Unit, f.PerSecond = "observations", true
}
