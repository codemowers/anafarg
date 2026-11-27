package render

import (
	"math"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/presentation"
	"github.com/codemowers/anafarg/internal/units"
)

// Usage stays on its own scale. An adaptive reference enters the history only
// when the usage peak reaches 70% of its range maximum; large limits cannot
// flatten the plot. Current reference values remain visible on a separate rail.
func drawUsageFocus(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) Geometry {
	lines := fr.Lines
	if fr.History != nil {
		lines = fr.History
	}
	var usage, refs []frame.Line
	stacked := map[int64]float64{}
	peak, current := 0.0, 0.0
	latest := int64(0)
	for _, l := range lines {
		if l.IsReference() {
			refs = append(refs, l)
			continue
		}
		usage = append(usage, l)
		for _, p := range l.Points {
			if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				continue
			}
			if fr.Stack {
				stacked[p.T] += math.Abs(p.V)
			} else {
				peak = math.Max(peak, math.Abs(p.V))
			}
			if p.T > latest {
				latest = p.T
			}
		}
	}
	for _, v := range stacked {
		peak = math.Max(peak, v)
	}
	for _, l := range usage {
		for _, p := range l.Points {
			if p.T == latest && !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
				if fr.Stack {
					current += math.Abs(p.V)
				} else {
					current = math.Max(current, math.Abs(p.V))
				}
			}
		}
	}
	threshold := fr.ReferenceRevealAt
	if threshold <= 0 {
		threshold = presentation.DefaultReferenceRevealAt
	}
	var visible []string
	if fr.ReferenceView == "adaptive" {
		for _, l := range refs {
			maximum := 0.0
			for _, p := range l.Points {
				if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
					maximum = math.Max(maximum, math.Abs(p.V))
				}
			}
			if maximum > 0 && peak >= threshold*maximum {
				usage = append(usage, l)
				visible = append(visible, l.Key)
			}
		}
	}
	focused := *fr
	focused.Lines, focused.History = usage, nil
	cols := min(len(refs), max(1, int(w/104)))
	rows := 0
	if cols > 0 {
		rows = (len(refs) + cols - 1) / cols
	}
	rail := 38 * float64(rows)
	g := drawLines(c, &focused, x, y, w, math.Max(90, h-rail-8), o)
	g.References = visible
	if cols == 0 {
		return g
	}
	cw := w / float64(cols)
	for i, l := range refs {
		cx, cy := x+float64(i%cols)*cw, y+h-rail+float64(i/cols)*38
		value, ok := l.Last()
		name := l.BaseName
		if name == "" {
			name = l.Name
		}
		c.Text(cx, cy+10, Ellipsize(name, 10, Medium, cw-10), 10, l.Color, Start, Medium)
		text := "—"
		if ok {
			text = units.Format(math.Abs(value), fr.Unit, false)
			if value > 0 {
				text += " · " + units.Number(100*current/math.Abs(value)) + "% used"
			}
		}
		c.Text(cx, cy+25, Ellipsize(text, 10, Regular, cw-10), 10, o.Theme.Text, Start, Regular)
	}
	return g
}
