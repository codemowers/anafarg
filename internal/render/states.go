package render

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
	"math"
	"strings"
)

func drawStates(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) Geometry {
	t := o.Theme
	st := fr.States
	if len(st.Rows) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No state samples in this range.", t.Muted, o)
		return Geometry{}
	}
	colors := map[string]string{}
	var items []legendItem
	for _, d := range st.Defs {
		colors[d.Name] = d.Color
		items = append(items, legendItem{name: d.Name, color: d.Color})
	}
	legendRows, hiddenDefs := legendLayout(items, w, 2)
	legendH := float64(len(legendRows))*16 + 8
	plotTop := y + 4
	avail := h - legendH - 22 - 4
	rowH := math.Min(22, avail/float64(len(st.Rows)))
	shown := len(st.Rows)
	if rowH < 13 {
		rowH = 13
		shown = max(0, min(len(st.Rows), int(avail/rowH)))
	}
	if shown == 0 {
		drawMessage(c, x, y, w, h, "Too small", "Enlarge the panel to show states.", t.Muted, o)
		return Geometry{}
	}
	nameW := 0.0
	for _, r := range st.Rows[:shown] {
		nameW = math.Max(nameW, Measure(r.Name, 11, Regular))
	}
	nameW = math.Min(nameW, w*0.35)
	if o.Aligned {
		nameW = triageGutter(w) - 2
	}
	plotX := x + nameW + 10
	plotW := w - nameW - 10
	if o.Aligned {
		plotW -= triageGutter(w) + 8
	}
	plotH := rowH * float64(shown)
	drawTimeAxis(c, fr.Start, fr.End, plotX, plotTop, plotW, plotH, o)
	c.Clip(plotX, plotTop, plotW, plotH)
	for i, r := range st.Rows[:shown] {
		ry := plotTop + float64(i)*rowH
		for _, s := range r.Segments {
			x0 := timeX(s.From, fr.Start, fr.End, plotX, plotW)
			x1 := timeX(s.To, fr.Start, fr.End, plotX, plotW)
			c.Rect(x0, ry+2, math.Max(1, x1-x0-0.5), rowH-4, segmentColor(s, colors), 2)
			if since := segmentSince(s); s.To > since {
				label := strings.ReplaceAll(units.Duration(float64(s.To-since)/1000), " ", "")
				left, right := math.Max(x0, plotX), math.Min(x1-0.5, plotX+plotW)
				if right-left >= Measure(label, 10, Medium)+12 {
					color := ParseColor(segmentColor(s, colors))
					ink := "#ffffff"
					if 0.2126*float64(color.R)+0.7152*float64(color.G)+0.0722*float64(color.B) > 150 {
						ink = "#10201c"
					}
					c.Text(right-6, ry+rowH/2+3.5, label, 10, ink, End, Medium)
				}
			}
		}
	}
	c.Unclip()
	for i, r := range st.Rows[:shown] {
		ry := plotTop + float64(i)*rowH
		c.Text(x, ry+rowH/2+4, Ellipsize(r.Name, 11, Regular, nameW), 11, t.Text, Start, Regular)
	}
	if shown < len(st.Rows) {
		c.Text(x+w, plotTop+plotH+22+12, fmt.Sprintf("+%d more", len(st.Rows)-shown), 11, t.Muted, End, Regular)
	}
	drawLegend(c, items, legendRows, hiddenDefs, x, plotTop+plotH+22+12, w, o)
	return Geometry{X: plotX, Y: plotTop, W: plotW, H: plotH, Start: fr.Start, End: fr.End, Rows: shown}
}

func segmentColor(s frame.Segment, colors map[string]string) string {
	if s.Color != "" {
		return s.Color
	}
	return colors[s.State]
}

// Runtime and state intervals share duration placement and contrast rules.
func segmentSince(s frame.Segment) int64 {
	if s.Since > 0 {
		return s.Since
	}
	return s.From
}
