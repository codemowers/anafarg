package render

import (
	"testing"

	"github.com/codemowers/anafarg/internal/frame"
)

func TestSmoothLinesKeepsGapsAndMass(t *testing.T) {
	var pts []frame.Point
	for i := 0; i < 200; i++ {
		v := 0.0
		if i%2 == 0 {
			v = 2 // flapping between two quantised levels
		}
		pts = append(pts, frame.Point{T: int64(i) * 15000, V: v})
	}
	// A gap: the next segment starts far later.
	pts = append(pts, frame.Point{T: 10_000_000, V: 100}, frame.Point{T: 10_015_000, V: 100})
	out := smoothLines([]frame.Line{{Points: pts}}, 15000)[0].Points
	if v := out[100].V; v < 0.9 || v > 1.1 {
		t.Fatalf("flapping 0/2 should average near 1, got %v", v)
	}
	if out[199].V > 3 || out[200].V != 100 {
		t.Fatalf("averaging must not cross a gap: %v %v", out[199].V, out[200].V)
	}
	if pts[0].V != 2 {
		t.Fatal("input points must not be modified")
	}
}

func TestMonotoneCurveDoesNotOvershoot(t *testing.T) {
	in := []Pt{{0, 10}, {10, 10}, {20, 0}, {30, 0}, {40, 10}}
	for _, p := range monotoneCurve(in) {
		if p.Y < 0 || p.Y > 10 {
			t.Fatalf("overshoot at %+v", p)
		}
	}
	if len(monotoneCurve(in)) <= len(in) {
		t.Fatal("wide segments should be subdivided")
	}
}
