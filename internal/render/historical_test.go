package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"strings"
	"testing"
	"time"
)

func TestHistoricalAndEmptyStatesRemainVisible(t *testing.T) {
	at := time.Unix(1795700000, 0)
	options := Options{Theme: Dark, Loc: time.UTC, Now: at}
	historical := &frame.Frame{Title: "Worker latency", Start: at.Add(-time.Hour).UnixMilli(), End: at.UnixMilli(), NoData: &frame.NoData{Historical: true, LastAvailable: at.UnixMilli()}}
	svg, _ := FrameSVG(historical, 600, 250, options, "history")
	if !strings.Contains(string(svg), "Historical") || !strings.Contains(string(svg), "UTC") {
		t.Fatal("historical time marker missing", string(svg))
	}
	empty := &frame.Frame{Title: "Worker latency", NoMatch: true, NoData: &frame.NoData{Message: "No matching samples within 7d"}}
	svg, _ = FrameSVG(empty, 600, 250, options, "empty")
	if !strings.Contains(string(svg), "selected range and filters") || !strings.Contains(string(svg), "7d") {
		t.Fatal("empty panel collapsed without explanation", string(svg))
	}
}
