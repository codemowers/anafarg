package render

import (
	"math"
	"sort"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
)

// Countdown compares the current time remaining per entity. Lengths share a
// scale; elapsed deadlines remain visible as overdue instead of disappearing.
func drawCountdown(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) {
	t := o.Theme
	type row struct {
		name, color string
		seconds     float64
	}
	var rows []row
	maximum, nameW, valueW := 1.0, 0.0, 0.0
	text := func(v float64) string {
		if v < 0 {
			return "Overdue " + units.Duration(-v)
		}
		if v == 0 {
			return "Due now"
		}
		return units.Duration(v) + " left"
	}
	for _, line := range fr.Lines {
		v, ok := line.Last()
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		rows = append(rows, row{line.Name, line.Color, v})
		maximum = math.Max(maximum, v)
		nameW = math.Max(nameW, Measure(line.Name, 11, Regular))
		valueW = math.Max(valueW, Measure(text(v), 12, Medium))
	}
	if len(rows) == 0 {
		drawMessage(c, x, y, w, h, "No scheduled time", "No positive timestamp is available.", t.Muted, o)
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].seconds != rows[j].seconds {
			return rows[i].seconds < rows[j].seconds
		}
		return rows[i].name < rows[j].name
	})
	nameW = math.Min(nameW, w*.3)
	barX, barW := x+nameW+12, w-nameW-valueW-36
	if barW < 20 {
		drawMessage(c, x, y, w, h, "Too small", "Enlarge the panel to show countdowns.", t.Muted, o)
		return
	}
	shown := min(len(rows), max(1, int(h/30)))
	for i, r := range rows[:shown] {
		ry := y + float64(i)*30
		c.Text(x, ry+16, Ellipsize(r.name, 11, Regular, nameW), 11, t.Text, Start, Regular)
		c.Rect(barX, ry+6, barW, 14, t.Grid, 3)
		if r.seconds > 0 {
			c.Rect(barX, ry+6, math.Max(2, barW*r.seconds/maximum), 14, r.color, 3)
		}
		ink := t.Text
		if r.seconds <= 0 {
			ink = t.Warning
		}
		c.Text(x+w, ry+16, text(r.seconds), 12, ink, End, Medium)
	}
	if shown < len(rows) {
		c.Text(x+w, y+h, "More entities in chart details", 11, t.Muted, End, Regular)
	}
}
