package panel

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
	"math"
	"testing"
	"time"
)

func TestHelpAndNegativeHistogram(t *testing.T) {
	in := &Input{Spec: &v1alpha1.ChartSpec{}, Plan: &compile.Plan{Kind: catalog.KindHeatmap, Unit: "dBm", Family: &catalog.Family{Help: "Exporter help"}, Queries: []compile.Query{{}}}, Results: [][]prom.Series{{series(prom.Labels{"le": "-80"}, 1), series(prom.Labels{"le": "-60"}, 3), series(prom.Labels{"le": "+Inf"}, 4)}}, Step: time.Minute}
	f := Build(in)
	if f.Description != "Exporter help" || !f.Heatmap.Underflow || f.Heatmap.Bounds[0] != -80 {
		t.Fatalf("missing help or negative lower bucket: %+v", f)
	}
	if f.Heatmap.Rates[0][0] != 1 || f.Heatmap.Rates[0][1] != 2 || f.Heatmap.Rates[0][2] != 1 {
		t.Fatal(f.Heatmap.Rates)
	}
	in.Spec.Description = "Configured help"
	in.Spec.Render = "line"
	f = Build(in)
	if f.Description != "Configured help" || len(f.Lines) != 3 {
		t.Fatalf("override or bucket lines missing: %+v", f)
	}
	if f.Lines[0].Name == "-80 dBm … -80 dBm" || math.IsNaN(f.Lines[0].Points[0].V) {
		t.Fatal(f.Lines[0])
	}
}

func TestRSSIExploreDefaultsAndBandOverride(t *testing.T) {
	name := "radio_rssi_samples_dbm"
	fam := catalog.Infer("radio", name, map[string]bool{name + "_bucket": true}, nil)
	in := &Input{Spec: &v1alpha1.ChartSpec{}, Plan: &compile.Plan{Kind: catalog.KindHeatmap, Unit: fam.Unit, Family: fam}, Results: [][]prom.Series{{series(prom.Labels{"le": "0"}, 1), series(prom.Labels{"le": "+Inf"}, 2)}}}
	f := Build(in)
	if f.Heatmap.BoundUnit != "dBm" || len(f.Bands) != 3 || f.Heatmap.Bounds[0] != 0 {
		t.Fatalf("RSSI inference lost colors, units or zero boundary: %+v", f)
	}
	in.Spec.Bands = []v1alpha1.Band{{Color: "#123456", Label: "Custom"}}
	if got := Build(in).Bands; len(got) != 1 || got[0].Label != "Custom" {
		t.Fatal("explicit bands must override defaults", got)
	}
	if got := defaultBands("transmitter_power_dbm", "dBm"); len(got) != 0 {
		t.Fatal("dBm alone must not imply RSSI quality", got)
	}
}

func TestTimestampIntervalsUseInfoNamesWithoutProcessUptime(t *testing.T) {
	now := time.Unix(1000, 0)
	in := &Input{Spec: &v1alpha1.ChartSpec{Render: "runtime"}, Plan: &compile.Plan{Kind: catalog.KindLine, Family: &catalog.Family{Timestamp: true}, Enrich: &compile.EnrichPlan{Keys: []string{"instance"}, Labels: []string{"name"}}}, Start: now.Add(-time.Hour), End: now, Step: time.Minute, Now: now, Results: [][]prom.Series{{{Labels: prom.Labels{"instance": "one"}, Points: []prom.Point{{T: now.Add(-time.Minute).UnixMilli(), V: 900}}}}}, Info: []prom.Series{{Labels: prom.Labels{"instance": "one", "name": "Kitchen"}}}}
	f := Build(in)
	if f.States == nil || f.States.Runtime || len(f.States.Rows) != 1 || f.States.Rows[0].Name != "Kitchen" {
		t.Fatalf("timestamp intervals should show joined names and elapsed duration: %+v", f.States)
	}
}
