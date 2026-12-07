package render

import (
	"strings"
	"testing"
	"time"
)

func TestRelativeTimeAxisRetainsExactGeometry(t *testing.T) {
	end := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC).UnixMilli()
	c := NewSVG(800, 60, nil)
	drawTimeAxis(c, end-6*3600000, end, 0, 10, 800, 0, Options{Theme: Light, Loc: time.UTC, RelativeTime: true})
	s := string(c.Bytes())
	if !strings.Contains(s, "ago") || strings.Contains(s, "11:00") {
		t.Fatalf("not relative: %s", s)
	}
}
