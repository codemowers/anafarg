package render

import (
	"github.com/codemowers/anafarg/internal/units"
	"math"
)

func timeX(t int64, start, end int64, x, w float64) float64 {
	if end <= start {
		return x
	}
	return x + float64(t-start)/float64(end-start)*w
}

func drawTimeAxis(c Canvas, start, end int64, x, y, w, h float64, o Options) {
	t := o.Theme
	ticks, step := units.TimeTicks(start, end, int(math.Max(2, w/90)), o.loc())
	for _, tk := range ticks {
		tx := timeX(tk, start, end, x, w)
		c.Rect(tx, y, 1, h, WithAlpha(t.Grid, 0.7), 0)
		label := units.TimeLabel(tk, step, o.loc())
		if o.RelativeTime {
			label = units.Duration(float64(end-tk)/1000) + " ago"
			if tk == end {
				label = "now"
			}
		}
		lw := Measure(label, labelSize, Regular)
		if tx-lw/2 < x-4 || tx+lw/2 > x+w+4 {
			continue
		}
		c.Text(tx, y+h+14, label, labelSize, t.Muted, Middle, Regular)
	}
}
