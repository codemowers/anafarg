package server

import (
	"strings"
	"testing"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/layout"
	"github.com/codemowers/anafarg/internal/store"
)

func testCatalog(job string, names ...string) *catalog.Catalog {
	c := &catalog.Catalog{Jobs: map[string]*catalog.Job{job: {Name: job}}, Families: map[string]map[string]*catalog.Family{job: {}}}
	for _, name := range names {
		c.Families[job][name] = catalog.Infer(job, name, nil, nil)
	}
	return c
}

func TestOptionalSeriesMissing(t *testing.T) {
	c := testCatalog("gpu", "drm_memory_used_bytes")
	optional := func(names ...string) *v1alpha1.ChartSpec {
		spec := &v1alpha1.ChartSpec{}
		for _, name := range names {
			spec.Series = append(spec.Series, v1alpha1.SeriesRef{Job: v1alpha1.AllJobs, Name: name, Optional: true})
		}
		return spec
	}
	if !optionalSeriesMissing(optional("DCGM_FI_DEV_FB_USED_BYTES"), c) {
		t.Fatal("a chart of undiscovered optional series is hidden")
	}
	if optionalSeriesMissing(optional("DCGM_FI_DEV_FB_USED_BYTES", "drm_memory_used_bytes"), c) {
		t.Fatal("one discovered optional series keeps the chart")
	}
	if optionalSeriesMissing(optional("DCGM_FI_DEV_FB_USED_BYTES"), nil) {
		t.Fatal("unknown discovery never hides a chart")
	}
	required := optional("DCGM_FI_DEV_FB_USED_BYTES")
	required.Series[0].Optional = false
	if optionalSeriesMissing(required, c) {
		t.Fatal("a missing required series stays visible as an error")
	}
	combined := &v1alpha1.ChartSpec{Series: []v1alpha1.SeriesRef{{Optional: true, Combine: &v1alpha1.Combine{Op: "ratio", Of: []v1alpha1.FamilyRef{{Job: "gpu", Name: "drm_memory_used_bytes"}, {Job: "gpu", Name: "drm_memory_total_bytes"}}}}}}
	if !optionalSeriesMissing(combined, c) {
		t.Fatal("an optional combine needs every operand")
	}
}

func TestWithoutEmptyHeadings(t *testing.T) {
	items := []layout.Item{{Heading: "GPU"}, {Heading: "NVIDIA"}, {ID: "a"}, {Heading: "empty"}}
	got := withoutEmptyHeadings(items)
	if len(got) != 2 || got[0].Heading != "NVIDIA" || got[1].ID != "a" {
		t.Fatalf("headings without content are dropped: %+v", got)
	}
}

func TestLlamaHidesAbsentGPUExporters(t *testing.T) {
	st, err := store.NewFileStore("../../chart/files/llama")
	if err != nil {
		t.Fatal(err)
	}
	c := testCatalog("llama", "llamacpp:prompt_tokens_total", "llamacpp:tokens_predicted_total", "llamacpp:requests_processing", "llamacpp:requests_deferred", "container_memory_working_set_bytes", "drm_memory_used_bytes")
	var walk func([]v1alpha1.LayoutItem)
	walk = func(items []v1alpha1.LayoutItem) {
		for _, item := range items {
			if item.Row != nil {
				walk(item.Row.Children)
			}
			if item.Chart == nil {
				continue
			}
			hidden := optionalSeriesMissing(item.Chart, c)
			gpu := strings.HasPrefix(item.ID, "h100-") || item.ID == "gpu-utilization" || item.ID == "gpu-frequency"
			if hidden != gpu {
				t.Errorf("%s hidden=%v", item.ID, hidden)
			}
		}
	}
	walk(st.Dashboards()[0].Spec.Layout.Stack)
}
