package panel

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/render"
)

// legendText matches drawn text, not the hover metadata on the series.
var legendText = regexp.MustCompile(`>[^<]*qwen3[^<]*<`)

func TestLoneGroupIsNamedInLegend(t *testing.T) {
	now := time.UnixMilli(100000)
	build := func(queries ...compile.Query) *Input {
		in := &Input{
			Spec:  &v1alpha1.ChartSpec{Title: "Tokens in"},
			Plan:  &compile.Plan{Title: "Tokens in", Kind: catalog.KindLine, Queries: queries},
			Start: now.Add(-time.Minute), End: now, Step: time.Minute, Now: now,
		}
		for range queries {
			in.Results = append(in.Results, []prom.Series{{Labels: prom.Labels{"model": "qwen3"}, Points: []prom.Point{{T: 40000, V: 1}, {T: 100000, V: 2}}}})
		}
		return in
	}
	by := []string{"model"}
	for name, queries := range map[string][]compile.Query{
		"single":  {{GroupBy: by}},
		"overlay": {{Legend: "p50", GroupBy: by}, {Legend: "p95", GroupBy: by}},
	} {
		f := Build(build(queries...))
		for _, line := range f.Lines {
			if !strings.Contains(line.Name, "qwen3") {
				t.Fatalf("%s: line name %q", name, line.Name)
			}
		}
		svg, _ := render.FrameSVG(f, 600, 300, render.Options{}, "t")
		if !legendText.Match(svg) {
			t.Fatalf("%s: legend lacks the model: %s", name, svg)
		}
		f.HideGroups(by)
		svg, _ = render.FrameSVG(f, 600, 300, render.Options{}, "t")
		if legendText.Match(svg) {
			t.Fatalf("%s: legend repeats the heading: %s", name, svg)
		}
	}
	svg, _ := render.FrameSVG(Build(build(compile.Query{})), 600, 300, render.Options{}, "t")
	if legendText.Match(svg) {
		t.Fatal("ungrouped series gained a legend")
	}
}
