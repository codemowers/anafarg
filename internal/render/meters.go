package render

import (
	"fmt"
	"math"

	"github.com/codemowers/anafarg/internal/frame"
)

// Usage colors interpolate through declarative ratio/color stops. Outside
// the scale, the first/last color holds, including over-capacity readings.
var defaultUsageScale = []frame.ColorStop{
	{Value: 0.8, Color: "#2fb990"},
	{Value: 0.9, Color: "#e8c33d"},
	{Value: 0.95, Color: "#e5484d"},
}

func usageColor(stops []frame.ColorStop, ratio float64) string {
	if len(stops) == 0 {
		stops = defaultUsageScale
	}
	if ratio <= stops[0].Value {
		return stops[0].Color
	}
	for i := 1; i < len(stops); i++ {
		if ratio > stops[i].Value {
			continue
		}
		a, b := stops[i-1], stops[i]
		f := (ratio - a.Value) / (b.Value - a.Value)
		ca, cb := ParseColor(a.Color), ParseColor(b.Color)
		blend := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*f)) }
		return fmt.Sprintf("#%02x%02x%02x", blend(ca.R, cb.R), blend(ca.G, cb.G), blend(ca.B, cb.B))
	}
	return stops[len(stops)-1].Color
}

func drawMeters(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) {
	t := o.Theme
	m := fr.Meters
	if len(m.Rows) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No entities have both usage and capacity.", t.Muted, o)
		return
	}
	// Label columns take what they need up to 45% of the width; meters
	// share the rest.
	labelW := make([]float64, len(m.Columns))
	for i, col := range m.Columns {
		labelW[i] = Measure(col, 11, Medium)
		for _, r := range m.Rows {
			if i < len(r.Labels) {
				labelW[i] = math.Max(labelW[i], Measure(r.Labels[i], textSize, Regular))
			}
		}
		labelW[i] += 16
	}
	total := 0.0
	for _, lw := range labelW {
		total += lw
	}
	if limit := w * 0.45; total > limit {
		for i := range labelW {
			labelW[i] *= limit / total
		}
		total = limit
	}
	meterW := (w - total) / math.Max(1, float64(len(m.Titles)))
	const rowH = 30.0
	cy := y + 12
	cx := x
	for i, col := range m.Columns {
		c.Text(cx, cy, Ellipsize(col, 11, Medium, labelW[i]-8), 11, t.Muted, Start, Medium)
		cx += labelW[i]
	}
	for _, title := range m.Titles {
		c.Text(cx, cy, Ellipsize(title, 11, Medium, meterW-8), 11, t.Muted, Start, Medium)
		cx += meterW
	}
	c.Rect(x, cy+6, w, 1, t.Border, 0)
	maxRows := int((h - 24) / rowH)
	for r, row := range m.Rows {
		if r >= maxRows {
			c.Text(x+w, y+h-2, fmt.Sprintf("+%d more", len(m.Rows)-r), 11, t.Muted, End, Regular)
			break
		}
		ry := cy + 8 + float64(r)*rowH
		cx = x
		for i, label := range row.Labels {
			c.Text(cx, ry+18, Ellipsize(label, textSize, Regular, labelW[i]-8), textSize, t.Text, Start, Regular)
			cx += labelW[i]
		}
		for _, cell := range row.Cells {
			bw := meterW - 16
			if cell.Missing {
				c.Text(cx, ry+14, "—", 11, t.Muted, Start, Regular)
				cx += meterW
				continue
			}
			if cell.CapacityStatus != "" {
				c.Text(cx, ry+14, Ellipsize(cell.Text, 11, Regular, bw), 11, t.Muted, Start, Regular)
				cx += meterW
				continue
			}
			pct := fmt.Sprintf("%.0f%%", cell.Ratio*100)
			c.Text(cx, ry+12, Ellipsize(cell.Text, 11, Regular, bw-Measure(pct, 11, Medium)-8), 11, t.Muted, Start, Regular)
			c.Text(cx+bw, ry+12, pct, 11, t.Text, End, Medium)
			c.Rect(cx, ry+17, bw, 5, t.Grid, 2.5)
			c.Rect(cx, ry+17, math.Max(2, math.Min(1, cell.Ratio)*bw), 5, usageColor(m.ColorScale, cell.Ratio), 2.5)
			cx += meterW
		}
	}
}
