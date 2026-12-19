package render

import (
	"fmt"
	"math"
)

const legendLabelWidth = 160.0

type legendItem struct {
	name, value, color string
	dashed             bool
}

// legendLayout returns rows of item indexes that fit in width. When items
// overflow, every row reserves room for the "+N more" note.
func legendLayout(items []legendItem, width float64, maxRows int) ([][]int, int) {
	rows, hidden := legendRows(items, width, maxRows)
	if hidden > 0 {
		rows, hidden = legendRows(items, width-64, maxRows)
	}
	return rows, hidden
}

func legendRows(items []legendItem, width float64, maxRows int) ([][]int, int) {
	var rows [][]int
	var cur []int
	used := 0.0
	for i, it := range items {
		iw := 16 + math.Min(legendLabelWidth, Measure(it.name, 11, Regular))
		if it.value != "" {
			iw += 6 + Measure(it.value, 11, Medium)
		}
		iw += 14
		if used+iw > width && len(cur) > 0 {
			rows = append(rows, cur)
			cur, used = nil, 0
			if len(rows) == maxRows {
				return rows, len(items) - i
			}
		}
		cur = append(cur, i)
		used += iw
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows, 0
}

func drawLegend(c Canvas, items []legendItem, rows [][]int, hidden int, x, y, w float64, o Options) {
	t := o.Theme
	for r, row := range rows {
		cx := x
		ly := y + float64(r)*16
		for _, i := range row {
			it := items[i]
			if it.dashed {
				c.Polyline([]Pt{{cx, ly - 4}, {cx + 10, ly - 4}}, it.color, 2, []float64{3, 2})
			} else {
				c.Rect(cx, ly-8, 10, 8, it.color, 2)
			}
			cx += 16
			nameW := Measure(it.name, 11, Regular)
			avail := x + w - cx
			if hidden > 0 {
				avail -= 64
			}
			if it.value != "" {
				avail -= 6 + Measure(it.value, 11, Medium)
			}
			avail = math.Max(0, math.Min(legendLabelWidth, avail))
			name := Ellipsize(it.name, 11, Regular, avail)
			c.Text(cx, ly, name, 11, t.Muted, Start, Regular)
			cx += math.Min(nameW, avail)
			if it.value != "" {
				cx += 6
				c.Text(cx, ly, it.value, 11, t.Text, Start, Medium)
				cx += Measure(it.value, 11, Medium)
			}
			cx += 14
		}
	}
	if hidden > 0 && len(rows) > 0 {
		c.Text(x+w, y+float64(len(rows)-1)*16, fmt.Sprintf("+%d more", hidden), 11, t.Muted, End, Regular)
	}
}
