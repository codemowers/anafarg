package render

import (
	"encoding/xml"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/frame"
	"strings"
	"testing"
)

func TestHelpReservesOneHeaderRow(t *testing.T) {
	f := &frame.Frame{Title: "Wi-Fi signal", Kind: "line", Start: 0, End: 60000, Step: 60000, Lines: []frame.Line{{Name: "Clock", Color: "#2fb990", Points: []frame.Point{{T: 0, V: -70}, {T: 60000, V: -60}}}}}
	opts := Options{Theme: Dark}
	_, before := FrameSVG(f, 500, 280, opts, "a")
	f.Description = strings.Repeat("Metric help with a newline\n", 20)
	svg, after := FrameSVG(f, 500, 280, opts, "b")
	if after.Y-before.Y != 16 || !strings.Contains(string(svg), "Metric help") || strings.Contains(string(svg), f.Description) {
		t.Fatalf("help must use one ellipsized line: %s", svg)
	}
	opts.HideHeader = true
	svg, _ = FrameSVG(f, 500, 280, opts, "c")
	if strings.Contains(string(svg), "Metric help") {
		t.Fatal("hidden header repeated help")
	}
}
func TestNegativeHistogramAndBands(t *testing.T) {
	low, high := -80.0, -67.0
	f := &frame.Frame{Title: "RSSI", Start: 0, End: 60000, Step: 60000, Heatmap: &frame.Heatmap{Underflow: true, Lower: -90, Bounds: []float64{-90, -80, -70, -60}, Overflow: true, Times: []int64{60000}, Rates: [][]float64{{0, 1, 2, 3, 0}}, BoundUnit: "dBm"}, Bands: []v1alpha1.Band{{Max: &low, Color: "#e5484d", Label: "Poor"}, {Min: &low, Max: &high, Color: "#e8c33d", Label: "Okay"}, {Min: &high, Color: "#2fb990", Label: "Good"}}}
	svg, g := FrameSVG(f, 600, 350, Options{Theme: Dark}, "h")
	for _, want := range []string{"−∞", "#e5484d", "#2fb990"} {
		if !strings.Contains(string(svg), want) {
			t.Fatalf("missing %q", want)
		}
	}
	for _, label := range []string{"Poor", "Okay", "Good"} {
		if strings.Contains(string(svg), label) {
			t.Fatal("quality legend should be hidden")
		}
	}
	var doc struct {
		Rects []struct {
			Width   string `xml:"width,attr"`
			Fill    string `xml:"fill,attr"`
			Opacity string `xml:"fill-opacity,attr"`
		} `xml:"g>rect"`
	}
	if err := xml.Unmarshal(svg, &doc); err != nil {
		t.Fatal(err)
	}
	whiteBackground := false
	for _, r := range doc.Rects {
		if r.Width == fmtWidth(g.W) && r.Fill == "#ffffff" && r.Opacity == "" {
			whiteBackground = true
		}
		if r.Width == fmtWidth(g.W) && r.Opacity != "" {
			t.Fatal("value bands must not tint empty cells")
		}
	}
	if !whiteBackground {
		t.Fatal("heatmap must leave empty cells white")
	}
	if !strings.Contains(string(svg), Light.HeatColor(1)) {
		t.Fatal("heatmap must retain its blue density scale")
	}
}

func fmtWidth(w float64) string { return f(w) }
