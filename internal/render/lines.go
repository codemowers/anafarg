package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
	"math"
	"sort"
)

func drawLines(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) Geometry {
	if fr.History != nil {
		pooled := *fr
		pooled.Lines = fr.History
		fr = &pooled
	}
	t := o.Theme
	raw := fr.Lines
	if fr.Smooth {
		cp := *fr
		cp.Lines = smoothLines(fr.Lines, fr.Step)
		fr = &cp
	}
	curve := func(p []Pt) []Pt { return p }
	if fr.Smooth {
		curve = monotoneCurve
	}
	if len(fr.Lines) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No series matched in this time range.", t.Muted, o)
		return Geometry{}
	}
	start, end := fr.Start, fr.End
	gap := 2 * fr.Step
	if gap <= 0 {
		gap = 60000
	}

	// Stack values over the union of timestamps.
	var ts []int64
	if fr.Stack {
		set := map[int64]bool{}
		for _, l := range fr.Lines {
			for _, p := range l.Points {
				set[p.T] = true
			}
		}
		for k := range set {
			ts = append(ts, k)
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	}
	stacked := make([]map[int64][2]float64, len(fr.Lines))
	mirrored := false
	for _, l := range fr.Lines {
		mirrored = mirrored || l.Mirrored()
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	if fr.Stack {
		// Each side of a mirrored chart stacks outward from zero.
		above, below := map[int64]float64{}, map[int64]float64{}
		for i, l := range fr.Lines {
			base := above
			if l.Mirrored() {
				base = below
			}
			stacked[i] = map[int64][2]float64{}
			vals := map[int64]float64{}
			for _, p := range l.Points {
				vals[p.T] = p.V
			}
			for _, tt := range ts {
				b := base[tt]
				top := b + vals[tt]
				if l.IsReference() {
					top = vals[tt]
					b = 0
				} else {
					base[tt] = top
				}
				stacked[i][tt] = [2]float64{b, top}
				lo, hi = math.Min(lo, math.Min(b, top)), math.Max(hi, math.Max(b, top))
			}
		}
	} else {
		for _, l := range fr.Lines {
			for _, p := range l.Points {
				lo, hi = math.Min(lo, p.V), math.Max(hi, p.V)
			}
		}
	}
	for _, th := range fr.Thresholds {
		lo, hi = math.Min(lo, th.Value), math.Max(hi, th.Value)
	}
	if math.IsInf(lo, 1) {
		drawMessage(c, x, y, w, h, "No data", "Series matched but have no samples in this range.", t.Muted, o)
		return Geometry{}
	}
	if lo > 0 && !fr.Timestamp {
		lo = 0
	}
	if mirrored {
		hi = math.Max(hi, 0)
	}
	if fr.Min != nil {
		lo = *fr.Min
	}
	if fr.Max != nil {
		hi = *fr.Max
	}
	if hi <= lo {
		hi = lo + math.Max(1, math.Abs(lo)*0.1)
	}

	// Legend below the plot, unless a single ungrouped series (value is in the header).
	var items []legendItem
	names := legendNames(raw, fr.ExplicitLegend)
	if len(raw) > 1 || fr.ExplicitLegend || soleGroup(raw) != "" {
		for i, l := range raw {
			v := ""
			if last, ok := l.Last(); ok {
				if l.Mirrored() {
					last = math.Abs(last)
				}
				v = o.format(fr, last)
			}
			items = append(items, legendItem{names[i], v, l.Color, l.Dashed})
		}
	}
	for _, band := range fr.Bands {
		if band.Label != "" {
			items = append(items, legendItem{band.Label, "", band.Color, false})
		}
	}
	rows, hidden := legendLayout(items, w, 3)
	legendH := 0.0
	if len(rows) > 0 {
		legendH = float64(len(rows))*16 + 8
	}
	plotTop := y + 4
	plotH := h - legendH - 22
	if plotH < 30 {
		plotH = math.Max(20, h-22)
		rows, legendH = nil, 0
	}
	ticks := units.Ticks(lo, hi, int(math.Max(2, math.Min(6, plotH/36))), fr.Unit)
	// Extending the domain to the next nice tick would put timestamps in
	// the future; their axis keeps the data range.
	if fr.Timestamp {
		pad := (hi - lo) * 0.05
		lo, hi = lo-pad, hi+pad
		ticks = units.Ticks(lo, hi, int(math.Max(2, math.Min(6, plotH/36))), fr.Unit)
	}
	if len(ticks) > 0 && fr.Max == nil && !fr.Timestamp && ticks[len(ticks)-1] < hi {
		step := hi - lo
		if len(ticks) > 1 {
			step = ticks[1] - ticks[0]
		}
		ticks = append(ticks, ticks[len(ticks)-1]+step)
	}
	if len(ticks) > 0 && fr.Max == nil && !fr.Timestamp {
		hi = math.Max(hi, ticks[len(ticks)-1])
	}
	// The mirrored side gets a labelled tick below its deepest value too.
	if mirrored && len(ticks) > 1 && fr.Min == nil && ticks[0] > lo {
		ticks = append([]float64{ticks[0] - (ticks[1] - ticks[0])}, ticks...)
		lo = ticks[0]
	}
	labelW := 0.0
	labels := make([]string, len(ticks))
	for i, v := range ticks {
		if mirrored {
			v = math.Abs(v)
		}
		labels[i] = o.axisFormat(fr, v)
		labelW = math.Max(labelW, Measure(labels[i], labelSize, Regular))
	}
	if o.Aligned {
		labelW = triageGutter(w)
	}
	plotX := x + labelW + 8
	plotW := w - labelW - 8
	if o.Aligned {
		plotW -= triageGutter(w) + 8
	}
	yOf := func(v float64) float64 { return plotTop + plotH - (v-lo)/(hi-lo)*plotH }

	drawValueBands(c, fr.Bands, plotX-5, plotTop, 3, plotH, yOf, 1)
	for i, v := range ticks {
		ty := yOf(v)
		if ty < plotTop-1 || ty > plotTop+plotH+1 {
			continue
		}
		color := t.Grid
		if v == 0 && lo < 0 {
			color = t.Axis
		}
		c.Rect(plotX, ty, plotW, 1, color, 0)
		c.Text(plotX-8, ty+3.5, Ellipsize(labels[i], labelSize, Regular, labelW), labelSize, t.Muted, End, Regular)
	}
	drawTimeAxis(c, start, end, plotX, plotTop, plotW, plotH, o)
	c.Rect(plotX, plotTop+plotH, plotW, 1, t.Axis, 0)

	c.Clip(plotX, plotTop-2, plotW, plotH+4)
	xOf := func(tt int64) float64 { return timeX(tt, start, end, plotX, plotW) }
	if fr.Stack {
		for i, l := range fr.Lines {
			if l.IsReference() {
				continue
			}
			var top, bottom []Pt
			flush := func() {
				if len(top) > 1 {
					top, bottom = curve(top), curve(bottom)
					poly := append([]Pt{}, top...)
					for j := len(bottom) - 1; j >= 0; j-- {
						poly = append(poly, bottom[j])
					}
					c.Polygon(poly, WithAlpha(l.Color, 0.32))
				}
				top, bottom = nil, nil
			}
			var prev int64
			for j, tt := range ts {
				if j > 0 && tt-prev > gap {
					flush()
				}
				v := stacked[i][tt]
				top = append(top, Pt{xOf(tt), yOf(v[1])})
				bottom = append(bottom, Pt{xOf(tt), yOf(v[0])})
				prev = tt
			}
			flush()
		}
	}
	for i, l := range fr.Lines {
		c.Begin("series", map[string]string{"key": l.Key, "name": l.Name, "color": l.Color})
		var seg []Pt
		dash := []float64(nil)
		width := 1.6
		if l.Dashed {
			dash, width = []float64{5, 4}, 1.4
		}
		var prev int64
		emit := func() {
			if len(seg) == 1 {
				c.Circle(seg[0].X, seg[0].Y, 1.8, l.Color)
			}
			c.Polyline(curve(seg), l.Color, width, dash)
			seg = nil
		}
		if fr.Stack && !l.IsReference() {
			for j, tt := range ts {
				if j > 0 && tt-prev > gap {
					emit()
				}
				seg = append(seg, Pt{xOf(tt), yOf(stacked[i][tt][1])})
				prev = tt
			}
		} else {
			fillUnder := (l.Fill || (len(fr.Lines) == 1 && !l.IsReference())) && lo <= 0 && hi >= 0
			var area []Pt
			flushArea := func() {
				if fillUnder && len(area) > 1 {
					area = curve(area)
					poly := append(append([]Pt{}, area...), Pt{area[len(area)-1].X, yOf(0)}, Pt{area[0].X, yOf(0)})
					c.Polygon(poly, WithAlpha(l.Color, 0.20))
				}
				area = nil
			}
			for j, p := range l.Points {
				if j > 0 && p.T-prev > gap {
					flushArea()
					emit()
				}
				pt := Pt{xOf(p.T), yOf(p.V)}
				seg = append(seg, pt)
				area = append(area, pt)
				prev = p.T
			}
			flushArea()
		}
		emit()
		c.End()
	}
	for _, th := range fr.Thresholds {
		color := th.Color
		if color == "" {
			color = t.Warning
		}
		ty := yOf(th.Value)
		c.Polyline([]Pt{{plotX, ty}, {plotX + plotW, ty}}, color, 1.2, []float64{4, 3})
		if th.Label != "" {
			c.Text(plotX+plotW-4, ty-4, th.Label, labelSize, color, End, Regular)
		}
	}
	c.Unclip()
	if len(rows) > 0 {
		drawLegend(c, items, rows, hidden, x, plotTop+plotH+22+12, w, o)
	}
	return Geometry{X: plotX, Y: plotTop, W: plotW, H: plotH, YMin: lo, YMax: hi, Start: start, End: end}
}
