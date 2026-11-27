package panel

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
)

func nativeInput(points ...prom.HistPoint) *Input {
	return &Input{
		Spec:    &v1alpha1.ChartSpec{},
		Plan:    &compile.Plan{Kind: catalog.KindHeatmap, Unit: "seconds", Queries: []compile.Query{{}}},
		Results: [][]prom.Series{{{Labels: prom.Labels{}, Histograms: points}}},
		Step:    time.Minute, Now: time.Now(),
	}
}

func TestNativeHeatmapStableLayout(t *testing.T) {
	b := func(lo, hi, n float64) prom.Bucket { return prom.Bucket{Lower: lo, Upper: hi, Count: n} }
	f := Build(nativeInput(
		prom.HistPoint{T: 0, Buckets: []prom.Bucket{b(0.5, 1, 2), b(1, 2, 3)}},
		prom.HistPoint{T: 60000, Buckets: []prom.Bucket{b(1, 2, 4), b(2, 4, 1)}},
	))
	h := f.Heatmap
	if h.Lower != 0.5 || len(h.Bounds) != 3 || h.Overflow || len(f.Warnings) != 0 {
		t.Fatalf("unexpected heatmap %+v warnings %v", h, f.Warnings)
	}
	want := [][]float64{{2, 3, 0}, {0, 4, 1}}
	for i := range want {
		for j := range want[i] {
			if h.Rates[i][j] != want[i][j] {
				t.Fatalf("rates %v, want %v", h.Rates, want)
			}
		}
	}
}

func TestNativeHeatmapSchemaChangeKeepsMass(t *testing.T) {
	b := func(lo, hi, n float64) prom.Bucket { return prom.Bucket{Lower: lo, Upper: hi, Count: n} }
	f := Build(nativeInput(
		prom.HistPoint{T: 0, Buckets: []prom.Bucket{b(1, 4, 8)}},
		prom.HistPoint{T: 60000, Buckets: []prom.Bucket{b(1, 2, 1), b(2, 4, 3)}},
	))
	if len(f.Warnings) == 0 || !strings.Contains(f.Warnings[0], "rebinned") {
		t.Fatalf("expected a rebinning warning: %v", f.Warnings)
	}
	h := f.Heatmap
	if len(h.Bounds) != 2 || math.Abs(h.Rates[0][0]-4) > 1e-9 || math.Abs(h.Rates[0][1]-4) > 1e-9 {
		t.Fatalf("coarse bucket must split by log width: %+v", h)
	}
}

func TestNativeHeatmapMergesRows(t *testing.T) {
	var buckets []prom.Bucket
	total := 0.0
	for i := 0; i < 100; i++ {
		lo := math.Pow(2, float64(i)/4)
		buckets = append(buckets, prom.Bucket{Lower: lo, Upper: math.Pow(2, float64(i+1)/4), Count: float64(i)})
		total += float64(i)
	}
	f := Build(nativeInput(prom.HistPoint{T: 0, Buckets: buckets}))
	sum := 0.0
	for _, v := range f.Heatmap.Rates[0] {
		sum += v
	}
	if len(f.Heatmap.Bounds) > MaxHeatmapRows || sum != total {
		t.Fatalf("rows %d sum %v want <=%d and %v", len(f.Heatmap.Bounds), sum, MaxHeatmapRows, total)
	}
}
