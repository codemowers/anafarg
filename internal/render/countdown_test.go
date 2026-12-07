package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"strings"
	"testing"
)

func TestCountdownShowsTimeLeftAndOverdue(t *testing.T) {
	f := &frame.Frame{Kind: "countdown", Unit: "seconds", Lines: []frame.Line{{Name: "Kitchen", Color: "#2fb990", Points: []frame.Point{{T: 1, V: 7200}}}, {Name: "Hall", Color: "#2fb990", Points: []frame.Point{{T: 1, V: -60}}}}}
	svg, _ := FrameSVG(f, 600, 280, Options{Theme: Light}, "countdown")
	for _, text := range []string{"Kitchen", "2h left", "Hall", "Overdue 1m"} {
		if !strings.Contains(string(svg), text) {
			t.Fatalf("missing %q: %s", text, svg)
		}
	}
}
