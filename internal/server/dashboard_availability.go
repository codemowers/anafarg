package server

import (
	"context"
	"strings"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
)

type catalogAvailability struct {
	cat *catalog.Catalog
	err error
}

// dashboardMissingJobs checks declared dependencies without evaluating charts or
// expanding repeats. Optional overlay sources do not make a dashboard unavailable.
func (s *Server) dashboardMissingJobs(ctx context.Context, d *v1alpha1.ClusterDashboard, cache map[v1alpha1.ObjectRef]catalogAvailability) ([]string, string) {
	missing, failures := map[string]bool{}, map[string]bool{}
	check := func(override *v1alpha1.ObjectRef, job string) {
		// All-jobs sources do not require a particular exporter. In particular,
		// absent ALERTS samples are normal when no alert is active.
		if job == "*" {
			return
		}
		ref, err := s.promRef(override, v1alpha1.SourceReference(d.Spec.PrometheusRef, d.Spec.DataSourceRef))
		if err != nil {
			failures[err.Error()] = true
			return
		}
		result, ok := cache[ref]
		if !ok {
			src, err := s.Registry.Source(ctx, ref)
			result.err = err
			if err == nil {
				result.cat, result.err = src.Catalog(ctx)
			}
			cache[ref] = result
		}
		if result.err != nil {
			failures[ref.String()+": "+result.err.Error()] = true
			return
		}
		if _, exists := result.cat.Jobs[job]; !exists {
			missing[job] = true
		}
	}
	chart := func(spec *v1alpha1.ChartSpec) {
		if spec == nil {
			return
		}
		firstJob := ""
		if families := spec.Families(); len(families) > 0 {
			firstJob = families[0].Job
		}
		join := func(job string) {
			if job == "" {
				job = firstJob
			}
			check(v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef), job)
		}
		required := *spec
		required.Series, required.Where, required.Enrich = nil, nil, nil
		for _, family := range required.Families() {
			check(v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef), family.Job)
		}
		if len(spec.Series) == 0 && spec.Where != nil {
			join(spec.Where.Job)
		}
		for _, series := range spec.Series {
			if series.Optional {
				continue
			}
			if series.Combine != nil {
				for _, family := range series.Combine.Of {
					check(v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef), family.Job)
				}
			} else {
				check(v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef), series.Job)
			}
			where := series.Where
			if where == nil {
				where = spec.Where
			}
			if where != nil {
				join(where.Job)
			}
		}
		if spec.Enrich != nil {
			join(spec.Enrich.Job)
		}
	}
	var walk func([]v1alpha1.LayoutItem)
	walk = func(items []v1alpha1.LayoutItem) {
		for _, item := range items {
			chart(item.Chart)
			if item.ChartRef != "" {
				if c, ok := s.Store.Chart(item.ChartRef); ok {
					chart(&c.Spec)
				} else {
					failures["ClusterChart "+item.ChartRef+" is missing"] = true
				}
			}
			if item.Row != nil {
				walk(item.Row.Children)
			}
			if item.Catalog != nil {
				check(nil, item.Catalog.Job)
			}
			if item.Repeat != nil {
				if item.Repeat.Source != nil {
					check(nil, item.Repeat.Source.Job)
				}
				walk(item.Repeat.Stack)
			}
		}
	}
	walk(d.Spec.Layout.Stack)
	for _, variable := range d.Spec.Variables {
		if variable.Required && variable.Source != nil {
			check(nil, variable.Source.Job)
		}
	}
	return v1alpha1.SortedKeys(missing), strings.Join(v1alpha1.SortedKeys(failures), "; ")
}
