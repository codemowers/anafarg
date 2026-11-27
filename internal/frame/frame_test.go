package frame

import (
	"strconv"
	"testing"
)

func TestWheel(t *testing.T) {
	// Triad, then geometric halving of the gaps.
	want := []float64{145, 25, 265, 205, 85, 325, 175, 55, 295, 235, 115, 355}
	for i, w := range want {
		if got := WheelHue(i); got != w {
			t.Fatalf("hue %d = %v, want %v", i, got, w)
		}
	}
	// N colors are at least about 120/N degrees apart.
	for n := 3; n <= 48; n++ {
		minGap := 360.0
		for a := 0; a < n; a++ {
			for b := a + 1; b < n; b++ {
				d := WheelHue(a) - WheelHue(b)
				if d < 0 {
					d = -d
				}
				if d > 180 {
					d = 360 - d
				}
				if d < minGap {
					minGap = d
				}
			}
		}
		if minGap < 120/float64(n) {
			t.Fatalf("%d colors: closest pair %v° apart", n, minGap)
		}
	}
	if HashColor("m75q-1") != HashColor("m75q-1") {
		t.Fatal("hash colors must be stable")
	}
	seen := map[string]bool{}
	for i := 0; i < 500; i++ {
		seen[HashColor("node-"+strconv.Itoa(i))] = true
	}
	if len(seen) != HashSlots {
		t.Fatalf("hash colors should use %d slots, got %d", HashSlots, len(seen))
	}
}
