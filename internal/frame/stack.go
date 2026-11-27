package frame

import (
	"math"
	"sort"
)

// OrderStack puts steadier absolute loads next to zero, so volatile layers
// do not move every other boundary. Mirrored sides build out independently;
// ties keep stable identities and previously assigned colors.
func (f *Frame) OrderStack() {
	if !f.Stack || len(f.Lines) < 2 {
		return
	}
	score := make(map[string]float64, len(f.Lines))
	for _, l := range f.Lines {
		var variation, elapsed float64
		var prev Point
		have := false
		for _, p := range l.Points {
			if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				have = false
				continue
			}
			if have && p.T > prev.T {
				if f.Step <= 0 || p.T-prev.T <= 2*f.Step {
					variation += math.Abs(p.V - prev.V)
					elapsed += float64(p.T - prev.T)
				} else {
					variation += math.Abs(prev.V) + math.Abs(p.V)
				}
			}
			prev, have = p, true
		}
		if len(l.Points) > 0 {
			if l.Points[0].T > f.Start+f.Step {
				variation += math.Abs(l.Points[0].V)
			}
			if last := l.Points[len(l.Points)-1]; last.T < f.End-f.Step {
				variation += math.Abs(last.V)
			}
		}
		if elapsed > 0 {
			variation /= elapsed
		}
		score[l.Key] = variation
	}
	sort.SliceStable(f.Lines, func(i, j int) bool {
		a, b := f.Lines[i], f.Lines[j]
		if a.IsReference() != b.IsReference() {
			return !a.IsReference()
		}
		if a.Role.Layer() != b.Role.Layer() {
			return a.Role.Layer() < b.Role.Layer()
		}
		if score[a.Key] != score[b.Key] {
			return score[a.Key] < score[b.Key]
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Key < b.Key
	})
}
