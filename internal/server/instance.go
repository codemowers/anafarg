package server

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/prom"
)

// Only instances already present in authorized query results enter a frame.
func instanceURLs(spec *v1alpha1.ChartSpec, cat *catalog.Catalog, results [][]prom.Series) map[string]string {
	out := map[string]string{}
	for _, result := range results {
		for _, series := range result {
			instance := series.Labels["instance"]
			if instance == "" {
				continue
			}
			href := ""
			ambiguous := false
			for _, family := range spec.Families() {
				for _, ref := range cat.FamilyRefs(family.Job, family.Name) {
					if job := series.Labels["job"]; job != "" && job != ref.Job {
						continue
					}
					job := cat.Jobs[ref.Job]
					if job == nil {
						continue
					}
					candidate := frame.ExporterURL(job.TargetURLs[instance])
					if candidate == "" {
						continue
					}
					if href != "" && href != candidate {
						ambiguous = true
						break
					}
					href = candidate
				}
			}
			if ambiguous {
				continue
			}
			if href == "" {
				href = frame.ExporterURL(instance)
			}
			if href != "" {
				out[instance] = href
			}
		}
	}
	return out
}
