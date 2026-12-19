package server

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"slices"
	"time"
)

func visibleDatasets(all []catalog.Dataset, scope compile.Scope) []catalog.Dataset {
	out := []catalog.Dataset{}
	for _, d := range all {
		if scope.All || slices.Contains(scope.Namespaces, d.Namespace) {
			out = append(out, d)
		}
	}
	return out
}
func archiveSelection(src *catalog.Source, cat *catalog.Catalog, scope compile.Scope, p evalParams) (*catalog.Catalog, evalParams, error) {
	if !src.IsArchive() {
		return cat, p, nil
	}
	allowed := visibleDatasets(cat.Datasets, scope)
	if len(allowed) == 0 {
		return nil, p, &compile.AuthorizationError{Msg: "no readable recordings"}
	}
	selected := catalog.SelectDatasets(allowed, p.Dataset)
	if len(selected) == 0 {
		return nil, p, &compile.AuthorizationError{Msg: "recording unavailable"}
	}
	matching := selected[:0]
	for _, d := range selected {
		keep := true
		for label, values := range p.Vars {
			if len(values) > 0 && d.LabelNames != nil && !slices.Contains(d.LabelNames, label) && !slices.Contains(values, "") {
				keep = false
				break
			}
			if fixed, known := d.Labels[label]; known && len(values) > 0 && !slices.Contains(values, fixed) {
				keep = false
				break
			}
		}
		if keep {
			matching = append(matching, d)
		}
	}
	selected = matching
	if len(selected) == 0 {
		return nil, p, fmt.Errorf("no recordings match the selected labels")
	}
	start, end := selected[0].StartMS, selected[0].EndMS
	for _, d := range selected {
		start = min(start, d.StartMS)
		end = max(end, d.EndMS)
	}
	if !p.Fixed {
		p.Now = time.UnixMilli(end)
		if !p.RangeExplicit {
			p.Range = time.Duration(max(int64(1), end-start)) * time.Millisecond
		}
		p.Fixed = true
	}
	if p.Range <= 0 {
		return nil, p, fmt.Errorf("empty recording range")
	}
	out := catalog.DatasetsCatalog(cat, selected)
	out.Datasets = selected
	return out, p, nil
}
