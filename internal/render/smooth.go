package render

import (
	"math"

	"github.com/codemowers/anafarg/internal/frame"
)

// smoothLines averages each line with a centred triangular window, within
// gap-free segments only. Low-volume counters make rate() jump between a
// few quantised levels (k events per window); averaging over a few minutes
// shows the trend those levels sample. The window scales with the number
// of points so a panel looks alike at every range.
func smoothLines(lines []frame.Line, step int64) []frame.Line {
	out := make([]frame.Line, len(lines))
	for i, l := range lines {
		out[i] = l
		n := len(l.Points)
		half := max(1, min(10, n/40))
		if n < 5 {
			continue
		}
		pts := make([]frame.Point, n)
		gap := 2 * step
		if gap <= 0 {
			gap = 60000
		}
		// Segment boundaries: averaging never crosses a gap.
		seg := make([]int, n)
		for j := 1; j < n; j++ {
			seg[j] = seg[j-1]
			if l.Points[j].T-l.Points[j-1].T > gap {
				seg[j]++
			}
		}
		for j := range l.Points {
			sum, weight := 0.0, 0.0
			for k := -half; k <= half; k++ {
				m := j + k
				if m < 0 || m >= n || seg[m] != seg[j] || math.IsNaN(l.Points[m].V) {
					continue
				}
				w := float64(half + 1 - abs(k))
				sum += w * l.Points[m].V
				weight += w
			}
			pts[j] = frame.Point{T: l.Points[j].T, V: sum / weight}
		}
		out[i].Points = pts
	}
	return out
}

func abs(k int) int {
	if k < 0 {
		return -k
	}
	return k
}

// monotoneCurve interpolates points with a monotone cubic Hermite spline
// (Fritsch–Carlson): it never overshoots between samples, so rates stay
// non-negative and no peaks are invented. Segments closer than a few
// pixels are left straight, as curves add nothing visible there.
func monotoneCurve(p []Pt) []Pt {
	n := len(p)
	if n < 3 {
		return p
	}
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		dx := p[i+1].X - p[i].X
		if dx <= 0 {
			return p
		}
		d[i] = (p[i+1].Y - p[i].Y) / dx
	}
	m := make([]float64, n)
	m[0], m[n-1] = d[0], d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] <= 0 {
			m[i] = 0
		} else {
			m[i] = (d[i-1] + d[i]) / 2
		}
	}
	for i := 0; i < n-1; i++ {
		if d[i] == 0 {
			m[i], m[i+1] = 0, 0
			continue
		}
		a, b := m[i]/d[i], m[i+1]/d[i]
		if s := a*a + b*b; s > 9 {
			t := 3 / math.Sqrt(s)
			m[i], m[i+1] = t*a*d[i], t*b*d[i]
		}
	}
	out := []Pt{p[0]}
	for i := 0; i < n-1; i++ {
		dx := p[i+1].X - p[i].X
		steps := int(dx / 3)
		for k := 1; k < steps; k++ {
			t := float64(k) / float64(steps)
			t2, t3 := t*t, t*t*t
			y := (2*t3-3*t2+1)*p[i].Y + (t3-2*t2+t)*dx*m[i] + (-2*t3+3*t2)*p[i+1].Y + (t3-t2)*dx*m[i+1]
			out = append(out, Pt{p[i].X + t*dx, y})
		}
		out = append(out, p[i+1])
	}
	return out
}
