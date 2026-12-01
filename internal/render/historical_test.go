package render

import (
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/frame"
)

func TestEmptyChartShowsLastSampleWithoutHistory(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	last := now.Add(-3 * time.Hour)
	options := Options{Theme: Dark, Loc: time.UTC, Now: now}
	empty := &frame.Frame{Title: "Requests", NoMatch: true, Start: now.Add(-time.Hour).UnixMilli(), End: now.UnixMilli(), NoData: &frame.NoData{LastAvailable: last.UnixMilli()}}
	for _, hideHeader := range []bool{false, true} {
		options.HideHeader = hideHeader
		svg, _ := FrameSVG(empty, 600, 250, options, "empty")
		for _, want := range []string{"No samples for this window", "Last sample:", "2026-11-28 09:00:00 UTC", "3h ago"} {
			if !strings.Contains(string(svg), want) {
				t.Fatalf("missing %q in empty panel: %s", want, svg)
			}
		}
		if strings.Contains(string(svg), "Historical") {
			t.Fatal("empty chart rendered a historical banner")
		}
	}
	empty.NoData = &frame.NoData{Message: "No earlier samples found within 24h before the selected end time."}
	svg, _ := FrameSVG(empty, 600, 250, options, "empty")
	if !strings.Contains(string(svg), "No samples for this window") || !strings.Contains(string(svg), "24h") || strings.Contains(string(svg), "Last sample:") {
		t.Fatal("unknown last sample must show bounded lookup message", string(svg))
	}
}
