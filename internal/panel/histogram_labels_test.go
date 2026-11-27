package panel

import (
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
)

func TestHistogramBucketLabels(t *testing.T) {
	f := Build(&Input{
		Spec:    &v1alpha1.ChartSpec{Render: "line"},
		Plan:    &compile.Plan{Kind: catalog.KindHeatmap, Unit: "seconds", Queries: []compile.Query{{}}},
		Results: [][]prom.Series{{series(prom.Labels{"le": "0.1"}, 1, 2), series(prom.Labels{"le": "+Inf"}, 2, 3)}},
		Start:   time.Unix(0, 0), End: time.Unix(120, 0), Step: time.Minute,
	})
	if len(f.Lines) != 2 {
		t.Fatalf("missing bucket lines: %+v", f)
	}
	for _, line := range f.Lines {
		if !strings.Contains(line.Name, " … ") {
			t.Fatalf("bucket range must use an ellipsis: %q", line.Name)
		}
	}
}
