package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
)

// Capacity gauges use the same primitives in SVG and raster output. The arc
// encodes a ratio; the value retains the source unit instead of becoming %.
func drawGauges(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) {
	type entry struct {
		name string
		cell frame.MeterCell
	}
	var entries []entry
	for _, row := range fr.Meters.Rows {
		for i, cell := range row.Cells {
			name := strings.Join(row.Labels, " / ")
			if len(row.Cells) > 1 && i < len(fr.Meters.Titles) {
				name += " · " + fr.Meters.Titles[i]
			}
			entries = append(entries, entry{name, cell})
		}
	}
	if len(entries) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No entities have both usage and capacity.", o.Theme.Muted, o)
		return
	}
	maxCols, maxRows := max(1, int(w/110)), max(1, int(h/82))
	shown := min(len(entries), maxCols*maxRows)
	footer := 0.0
	if shown < len(entries) {
		footer = 16
		maxRows = max(1, int((h-footer)/82))
		shown = min(len(entries), maxCols*maxRows)
	}
	rows := (shown + maxCols - 1) / maxCols
	cols := (shown + rows - 1) / rows
	cw, ch := w/float64(cols), (h-footer)/float64(rows)
	for i, e := range entries[:shown] {
		cx := x + (float64(i%cols)+0.5)*cw
		top := y + float64(i/cols)*ch
		r := math.Min((cw-18)/2, ch-44)
		if r < 8 {
			continue
		}
		cy := top + 20 + r
		c.Text(cx, top+11, Ellipsize(e.name, 11, Medium, cw-12), 11, o.Theme.Text, Middle, Medium)
		arc := func(ratio float64, color string) {
			if ratio <= 0 {
				return
			}
			n := max(2, int(math.Ceil(64*ratio)))
			pts := make([]Pt, n+1)
			for j := range pts {
				a := math.Pi * (1 - ratio*float64(j)/float64(n))
				pts[j] = Pt{cx + r*math.Cos(a), cy - r*math.Sin(a)}
			}
			c.Polyline(pts, color, math.Max(3, math.Min(8, r*0.15)), nil)
		}
		arc(1, o.Theme.Grid)
		value, capacity := "—", ""
		if !e.cell.Missing {
			if e.cell.CapacityStatus == "" {
				arc(math.Max(0, math.Min(1, e.cell.Ratio)), usageColor(fr.Meters.ColorScale, e.cell.Ratio))
			}
			unit := e.cell.Unit
			if unit == "" {
				unit = fr.Unit
			}
			value = units.Format(e.cell.Used, unit, false)
			capacity = "/ " + units.Format(e.cell.Capacity, unit, false)
			if e.cell.CapacityStatus != "" {
				capacity = e.cell.CapacityStatus
			}
		}
		size := math.Max(10, math.Min(18, r*0.45))
		if width := Measure(value, size, Medium); width > 2*r-12 {
			size *= (2*r - 12) / width
		}
		c.Text(cx, cy-3, value, size, o.Theme.Text, Middle, Medium)
		c.Text(cx, cy+14, Ellipsize(capacity, 10, Regular, cw-12), 10, o.Theme.Muted, Middle, Regular)
	}
	if shown < len(entries) {
		c.Text(x+w, y+h-2, fmt.Sprintf("+%d more", len(entries)-shown), 11, o.Theme.Muted, End, Regular)
	}
}
