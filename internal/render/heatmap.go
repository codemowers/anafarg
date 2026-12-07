package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
	"math"
)

func drawHeatmap(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) Geometry {
	t := o.Theme
	hm := fr.Heatmap
	nb := len(hm.Bounds)
	if hm.Overflow {
		nb++
	}
	if nb == 0 || len(hm.Times) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No histogram observations in this range.", t.Muted, o)
		return Geometry{}
	}
	maxRate := 0.0
	for _, row := range hm.Rates {
		for _, v := range row {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				maxRate = math.Max(maxRate, v)
			}
		}
	}
	boundLabel := func(i int) string {
		if i >= len(hm.Bounds) {
			return units.Format(math.Inf(1), hm.BoundUnit, false)
		}
		return units.Format(hm.Bounds[i], hm.BoundUnit, false)
	}
	labelW := Measure(units.Format(hm.Lower, hm.BoundUnit, false), labelSize, Regular)
	for i := 0; i < nb; i++ {
		labelW = math.Max(labelW, Measure(boundLabel(i), labelSize, Regular))
	}
	if o.Aligned {
		labelW = triageGutter(w)
	}
	lowerLabel := units.Format(hm.Lower, hm.BoundUnit, false)
	if hm.Underflow {
		lowerLabel = "−∞"
		labelW = math.Max(labelW, Measure(lowerLabel, labelSize, Regular))
	}
	plotX, plotTop := x, y+4
	plotW, plotH := w-labelW-8, h-22-22
	if o.Aligned {
		plotX += triageGutter(w) + 8
		plotW -= triageGutter(w) + 8
	}
	rowH := plotH / float64(nb)
	step := fr.Step
	if step <= 0 {
		step = 60000
	}
	cellW := float64(step) / float64(fr.End-fr.Start) * plotW
	valueY := func(v float64) float64 {
		if math.IsInf(v, -1) {
			return plotTop + plotH
		}
		if math.IsInf(v, 1) {
			return plotTop
		}
		for i, upper := range hm.Bounds {
			if v <= upper {
				lower := hm.Lower
				if i > 0 {
					lower = hm.Bounds[i-1]
				}
				fraction := 0.0
				if upper > lower {
					fraction = math.Max(0, math.Min(1, (v-lower)/(upper-lower)))
				}
				if i == 0 && hm.Underflow {
					fraction = 1
				}
				return plotTop + plotH - (float64(i)+fraction)*rowH
			}
		}
		return plotTop + float64(0)
	}
	// Empty and missing cells stay white in either theme.
	c.Rect(plotX, plotTop, plotW, plotH, "#ffffff", 0)
	const levels = 32
	c.Clip(plotX, plotTop, plotW, plotH)
	for b := 0; b < nb; b++ {
		ry := plotTop + plotH - float64(b+1)*rowH
		// Merge horizontally adjacent cells of equal quantized color.
		runStart, runLevel := -1.0, -1
		var runEnd float64
		flush := func() {
			if runLevel > 0 {
				c.Rect(runStart, ry, runEnd-runStart, rowH, Light.HeatColor(float64(runLevel)/levels), 0)
			}
			runLevel = -1
		}
		for i, tt := range hm.Times {
			v := hm.Rates[i][b]
			level := 0
			if v > 0 && maxRate > 0 {
				level = int(math.Ceil(math.Sqrt(v/maxRate) * levels))
			}
			cx := timeX(tt-step, fr.Start, fr.End, plotX, plotW)
			if level == runLevel && math.Abs(cx-runEnd) < 0.5 {
				runEnd = cx + cellW
				continue
			}
			flush()
			runStart, runEnd, runLevel = cx, cx+cellW, level
		}
		flush()
	}
	c.Unclip()
	drawValueBands(c, fr.Bands, plotX+plotW+2, plotTop, 3, plotH, valueY, 1)

	// Label bucket boundaries: the lower edge is the first lower bound,
	// each row's upper edge its upper bound.
	every := int(math.Ceil(math.Max(32/rowH, float64(nb)/8)))
	if every < 1 {
		every = 1
	}
	c.Text(plotX+plotW+8, plotTop+plotH+3.5, lowerLabel, labelSize, t.Muted, Start, Regular)
	for b := every - 1; b < nb-1; b += every {
		ry := plotTop + plotH - float64(b+1)*rowH
		if plotTop+plotH-ry < 12 || ry-plotTop < 16 {
			continue // leave room for both endpoint labels
		}
		c.Text(plotX+plotW+8, ry+3.5, boundLabel(b), labelSize, t.Muted, Start, Regular)
	}
	// Always show the terminal boundary, especially +Inf for classic
	// histograms; the sparse tick stride need not land on the final bucket.
	c.Text(plotX+plotW+8, plotTop+3.5, boundLabel(nb-1), labelSize, t.Muted, Start, Regular)
	drawTimeAxis(c, fr.Start, fr.End, plotX, plotTop+plotH, plotW, 0, o)
	// Color scale.
	sy := y + h - 8
	c.Text(x, sy, "observations/s", 11, t.Muted, Start, Regular)
	rx := x + Measure("observations/s", 11, Regular) + 10
	for i := 0; i < 40; i++ {
		c.Rect(rx+float64(i)*2.5, sy-8, 2.6, 8, Light.HeatColor(float64(i)/39), 0)
	}
	c.Text(rx+106, sy, units.Format(maxRate, "", true), 11, t.Text, Start, Medium)
	return Geometry{X: plotX, Y: plotTop, W: plotW, H: plotH, Start: fr.Start, End: fr.End}
}
