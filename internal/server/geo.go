package server

import (
	"context"
	"time"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/units"
)

func (s *Server) evalGeo(ctx context.Context, v Viewer, id string, spec *api.ChartSpec, ref api.ObjectRef, p evalParams, src *catalog.Source, cat *catalog.Catalog) *frame.Frame {
	result := &frame.Frame{ID: id, Title: spec.Title, Kind: "map", Start: p.Now.Add(-p.Range).UnixMilli(), End: p.Now.UnixMilli(), EvaluatedAt: p.Now.UnixMilli()}
	if result.Title == "" {
		result.Title = "Coordinates"
	}
	// Geographic paths need temporal detail independent of panel width. Coarse
	// plot steps can turn an otherwise continuous trajectory into isolated points.
	step := geoStep(p.Range, src.MinStep)
	result.Step = step.Milliseconds()
	refs := []api.FamilyRef{spec.Geo.Latitude, spec.Geo.Longitude}
	if spec.Geo.Altitude != nil {
		refs = append(refs, *spec.Geo.Altitude)
	}
	axes := make([][]prom.Series, len(refs))
	identityLabels := []string{}
	for i, family := range refs {
		f, ok := cat.Family(family.Job, family.Name)
		if !ok {
			return errorFrame(id, result.Title, frame.ErrConfig, "coordinate family is not discovered", p.Now)
		}
		for key := range f.FixedLabels {
			identityLabels = append(identityLabels, key)
		}
		unit := units.Normalize(f.Unit)
		if f.Kind != catalog.KindLine {
			return errorFrame(id, result.Title, frame.ErrConfig, "coordinates require gauge families", p.Now)
		}
		if i < 2 && unit != "" && unit != "degrees" && unit != "deg" && unit != "°" {
			return errorFrame(id, result.Title, frame.ErrConfig, "latitude/longitude must use degrees", p.Now)
		}
		if i == 2 && unit != "" && unit != "meters" && unit != "m" {
			return errorFrame(id, result.Title, frame.ErrConfig, "altitude must use metres", p.Now)
		}
		axis := *spec
		axis.Geo = nil
		axis.Render = ""
		axis.Metric = &family
		plan, err := compile.Compile(&compile.Request{Spec: &axis, Catalog: cat, Vars: p.Vars, Scope: v.Scope, Step: step, Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) }})
		if err != nil {
			return historyError(id, result.Title, err, p.Now)
		}
		if len(plan.Queries) != 1 {
			return errorFrame(id, result.Title, frame.ErrConfig, "each coordinate role must resolve to one direct query", p.Now)
		}
		query := plan.Queries[0]
		samples, warnings, err := s.Engine.Range(ctx, ref.String(), src.Client, query.Expr, p.Range, step, plan.Window, p.Now)
		if err != nil {
			return historyError(id, result.Title, err, p.Now)
		}
		result.Warnings = append(result.Warnings, warnings...)
		result.Queries = append(result.Queries, frame.QueryLink{Title: []string{"Latitude", "Longitude", "Altitude"}[i], Expr: query.Expr})
		axes[i] = samples
	}
	gap := max(int64(5000), step.Milliseconds()*3)
	if spec.Geo.MaxGap != "" {
		d, _ := time.ParseDuration(spec.Geo.MaxGap)
		gap = d.Milliseconds()
	}
	geo, err := panel.Coordinates(axes, spec.Geo, spec.Render == "map3d", gap, identityLabels...)
	if err != nil {
		return errorFrame(id, result.Title, frame.ErrConfig, err.Error(), p.Now)
	}
	result.Geo = geo
	if len(geo.Tracks) == 0 {
		result.Warnings = append(result.Warnings, "No paired coordinates in this interval; positions are never inferred across missing fixes.")
	}
	return result
}

func geoStep(span, minimum time.Duration) time.Duration {
	if minimum <= 0 {
		minimum = 15 * time.Second
	}
	// Keep each axis inside the Prometheus range-query sample limit, while
	// retaining the source cadence for normal recording lengths.
	return max(minimum, (span/10000/time.Millisecond+1)*time.Millisecond)
}
