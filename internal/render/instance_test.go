package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"strings"
	"testing"
)

func TestInstanceLinksInTableAndIntervals(t *testing.T) {
	for _, states := range []bool{false, true} {
		fr := &frame.Frame{Title: "Exporter", Kind: "table", Start: 0, End: 60000, InstanceURLs: map[string]string{"10.0.0.1:9100": "https://10.0.0.1:9100/metrics"}, Table: &frame.Table{Columns: []string{"Endpoint"}, Rows: [][]string{{"10.0.0.1:9100"}}}}
		if states {
			fr.Kind = "state"
			fr.Table = nil
			fr.States = &frame.States{Defs: []frame.StateDef{{Name: "Up", Color: "#2fb990"}}, Rows: []frame.StateRow{{Name: "10.0.0.1:9100", Segments: []frame.Segment{{From: 0, To: 60000, State: "Up"}}}}}
		}
		svg, _ := FrameSVG(fr, 900, 300, Options{}, "links")
		if !strings.Contains(string(svg), `href="https://10.0.0.1:9100/metrics"`) || !strings.Contains(string(svg), `rel="noopener noreferrer"`) {
			t.Fatalf("missing exporter anchor: %s", svg)
		}
		fr.InstanceURLs["10.0.0.1:9100"] = "javascript://alert(1)"
		svg, _ = FrameSVG(fr, 900, 300, Options{}, "links")
		if strings.Contains(string(svg), `href=`) {
			t.Fatal("unsafe exporter link rendered")
		}
	}
}

func TestExplicitLegendKeepsCombination(t *testing.T) {
	lines := []frame.Line{{Name: "Kitchen · ntp", Labels: map[string]string{"name": "Kitchen", "task": "ntp"}}}
	if got := legendNames(lines, true); got[0] != "Kitchen · ntp" {
		t.Fatal(got)
	}
}
