package render

import (
	"fmt"
	"math"
	"time"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
)

func snapshotHeight(fr *frame.Frame, h float64) float64 {
	rows, _ := fr.SnapshotRows()
	if len(rows) == 0 || h < 210 {
		return 0
	}
	return math.Min(28+22*float64(len(rows)), h*0.5)
}

func drawSnapshot(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) {
	rows, latest := fr.SnapshotRows()
	if len(rows) == 0 {
		return
	}
	scale := fr.Snapshot.Scale
	for _, row := range rows {
		scale = math.Max(scale, math.Max(row.Positive, row.Negative))
	}
	if scale <= 0 {
		scale = 1
	}
	labelW := 0.0
	for _, row := range rows {
		labelW = math.Max(labelW, Measure(row.Name, 10, Regular))
	}
	labelW = math.Min(labelW+12, w*0.32)
	left, right := x+labelW, x+w
	center, half := (left+right)/2, (right-left)/2-3
	caption := "Latest"
	if latest > 0 {
		caption += " · " + time.UnixMilli(latest).In(o.loc()).Format("15:04:05")
	}
	c.Text(x, y+12, caption, 10, o.Theme.Muted, Start, Regular)
	c.Text(center-6, y+12, fr.Snapshot.Positive, 10, "#249ac4", End, Medium)
	c.Text(center+6, y+12, fr.Snapshot.Negative, 10, "#e87932", Start, Medium)
	maxRows := max(0, int((h-22)/22))
	if maxRows < len(rows) {
		maxRows = max(0, int((h-36)/22))
	}
	for i, row := range rows {
		if i >= maxRows {
			c.Text(x+w, y+h-1, fmt.Sprintf("+%d more", len(rows)-i), 10, o.Theme.Muted, End, Regular)
			break
		}
		ry := y + 22 + 22*float64(i)
		c.Text(x, ry+10, Ellipsize(row.Name, 10, Regular, labelW-8), 10, o.Theme.Text, Start, Regular)
		if row.Missing {
			c.Text(center, ry+10, "no sample", 10, o.Theme.Muted, Middle, Regular)
			continue
		}
		read, write := row.Positive/scale*half, row.Negative/scale*half
		// The bars and both rates share the node label's single baseline.
		// A translucent fill keeps text readable for long and short bars.
		if read > 0 {
			c.Rect(center-3-read, ry-2, read, 16, WithAlpha(frame.PaletteColor("cold", row.Name), 0.45), 1)
		}
		if write > 0 {
			c.Rect(center+3, ry-2, write, 16, WithAlpha(frame.PaletteColor("warm", row.Name), 0.45), 1)
		}
		c.Text(left+3, ry+10, units.Format(row.Positive, fr.Unit, fr.PerSecond), 10, o.Theme.Text, Start, Regular)
		c.Text(right-3, ry+10, units.Format(row.Negative, fr.Unit, fr.PerSecond), 10, o.Theme.Text, End, Regular)
	}
}
