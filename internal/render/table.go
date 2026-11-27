package render

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/frame"
	"math"
	"strings"
)

func drawTable(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) {
	t := o.Theme
	tb := fr.Table
	if len(tb.Rows) == 0 {
		drawMessage(c, x, y, w, h, "No data", "No rows matched.", t.Muted, o)
		return
	}
	n := len(tb.Columns)
	widths := make([]float64, n)
	for i, col := range tb.Columns {
		widths[i] = Measure(col, 11, Medium)
	}
	for _, row := range tb.Rows {
		for i := 0; i < n && i < len(row); i++ {
			widths[i] = math.Max(widths[i], Measure(row[i], textSize, Regular))
		}
	}
	total := 0.0
	for i := range widths {
		widths[i] += 16
		total += widths[i]
	}
	if total > w {
		// Shrink the widest columns first.
		for total > w {
			wi := 0
			for i := range widths {
				if widths[i] > widths[wi] {
					wi = i
				}
			}
			cut := math.Min(total-w, widths[wi]*0.25+1)
			widths[wi] -= cut
			total -= cut
		}
	}
	numeric := n > 0 && tb.Columns[n-1] != "" && looksNumeric(tb.Rows, n-1)
	rowH := 20.0
	cy := y + 12
	cx := x
	for i, col := range tb.Columns {
		if numeric && i == n-1 {
			c.Text(cx+widths[i]-8, cy, col, 11, t.Muted, End, Medium)
		} else {
			c.Text(cx, cy, Ellipsize(col, 11, Medium, widths[i]-8), 11, t.Muted, Start, Medium)
		}
		cx += widths[i]
	}
	c.Rect(x, cy+6, w, 1, t.Border, 0)
	maxRows := int((h - 24) / rowH)
	for r, row := range tb.Rows {
		if r >= maxRows {
			c.Text(x+w, y+h-2, fmt.Sprintf("+%d more", len(tb.Rows)-r), 11, t.Muted, End, Regular)
			break
		}
		ry := cy + 8 + float64(r)*rowH
		if r%2 == 1 {
			c.Rect(x, ry, w, rowH, WithAlpha(t.Grid, 0.6), 3)
		}
		cx = x
		for i := 0; i < n && i < len(row); i++ {
			if numeric && i == n-1 {
				c.Text(cx+widths[i]-8, ry+14, row[i], textSize, t.Text, End, Medium)
			} else {
				c.Text(cx, ry+14, Ellipsize(row[i], textSize, Regular, widths[i]-8), textSize, t.Text, Start, Regular)
			}
			cx += widths[i]
		}
	}
}

func looksNumeric(rows [][]string, col int) bool {
	for _, r := range rows {
		if col >= len(r) || r[col] == "" {
			continue
		}
		ch := r[col][0]
		return ch >= '0' && ch <= '9' || ch == '-' || ch == '.' || strings.HasPrefix(r[col], "−")
	}
	return false
}
