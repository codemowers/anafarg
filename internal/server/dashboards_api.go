package server

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/layout"
	"net/http"
	"sort"
	"strings"
	"time"
)

// listDashboards lists dashboards the caller may get.
func (s *Server) listDashboards(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	type item struct {
		Name              string   `json:"name"`
		Title             string   `json:"title"`
		Description       string   `json:"description,omitempty"`
		Shareable         bool     `json:"shareable,omitempty"`
		MissingJobs       []string `json:"missingJobs,omitempty"`
		AvailabilityError string   `json:"availabilityError,omitempty"`
	}
	out := []item{}
	availability := map[v1alpha1.ObjectRef]catalogAvailability{}
	for _, d := range s.Store.Dashboards() {
		allowed, err := s.Authz.Allowed(r.Context(), id, authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterDashboards, Name: d.Name, Verb: "get"})
		if err != nil {
			s.authorizeErr(w, err)
			return
		}
		if !allowed {
			continue
		}
		missing, availabilityErr := s.dashboardMissingJobs(r.Context(), d, availability)
		out = append(out, item{Name: d.Name, Title: d.Spec.Title, Description: d.Spec.Description, Shareable: d.Spec.Sharing.Namespaced,
			MissingJobs: missing, AvailabilityError: availabilityErr})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (len(out[i].MissingJobs) > 0) != (len(out[j].MissingJobs) > 0) {
			return len(out[j].MissingJobs) > 0
		}
		a, b := out[i].Title, out[j].Title
		if a == "" {
			a = out[i].Name
		}
		if b == "" {
			b = out[j].Name
		}
		if strings.EqualFold(a, b) {
			return out[i].Name < out[j].Name
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})
	writeJSON(w, http.StatusOK, map[string]any{"dashboards": out}, "private, no-store")
}

type metaVariable struct {
	v1alpha1.Variable
	Fixed  bool `json:"fixed,omitempty"`
	Pinned bool `json:"pinned,omitempty"`
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request, a *access) {
	if err := a.d.Spec.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, frame.ErrConfig, err.Error())
		return
	}
	p, err := s.params(r, a.d, 800)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	var finite *evalParams
	if ref, e := s.promRef(nil, v1alpha1.SourceReference(a.d.Spec.PrometheusRef, a.d.Spec.DataSourceRef)); e == nil {
		if src, e := s.Registry.Source(r.Context(), ref); e == nil && src.IsArchive() {
			cat, e := src.Catalog(r.Context())
			if e == nil {
				_, bound, e := archiveSelection(src, cat, a.viewer.Scope, p)
				if e == nil {
					p = bound
					finite = &bound
					r = r.WithContext(catalog.WithDataset(r.Context(), bound.Dataset))
				}
			}
		}
	}
	e := s.expand(r.Context(), a.d)
	s.resolveRepeats(r.Context(), a.viewer, e, p)
	titles := map[string]string{}
	for id, p := range e.Panels {
		t := id
		if p.Spec != nil && p.Spec.Title != "" {
			t = p.Spec.Title
		}
		titles[id] = t
	}
	interval := a.d.Spec.Time.UpdateInterval
	if interval == "" {
		interval = "30s"
	}
	rng := a.d.Spec.Time.Range
	if rng == "" {
		rng = "1h"
	}
	timeMeta := map[string]any{"range": rng, "updateInterval": interval}
	if finite != nil {
		timeMeta["range"] = fmt.Sprintf("%dms", finite.Range.Milliseconds())
		timeMeta["end"] = finite.Now.UTC().Format(time.RFC3339Nano)
		timeMeta["dataset"] = finite.Dataset
		timeMeta["finite"] = true
	}
	vars := []metaVariable{}
	for _, v := range a.d.Spec.Variables {
		vars = append(vars, metaVariable{Variable: v, Fixed: len(v.Values) > 0, Pinned: a.pinned[v.Label]})
	}
	title := a.d.Spec.Title
	if title == "" {
		title = a.d.Name
	}
	mode := "authenticated"
	if a.link != nil {
		mode = a.link.Spec.Access.Mode
		if mode == "" {
			mode = "unlisted"
		}
	}
	external := map[string]string{}
	if ref, err := s.promRef(nil, v1alpha1.SourceReference(a.d.Spec.PrometheusRef, a.d.Spec.DataSourceRef)); err == nil {
		if src, err := s.Registry.Source(r.Context(), ref); err == nil {
			if cat, err := src.Catalog(r.Context()); err == nil {
				external = cat.ExternalLabels
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": a.d.Name, "title": title, "description": a.d.Spec.Description,
		"externalLabels": external,
		"scroll":         a.d.Spec.Scroll == nil || *a.d.Spec.Scroll,
		"access":         mode, "base": a.base,
		"time":      timeMeta,
		"variables": vars, "layout": e.Layout, "titles": titles,
		"dynamicLayout": len(e.Repeats) > 0,
		"defaults":      map[string]int{"height": layout.DefaultHeight, "minWidthEm": layout.PanelMinWidthEm, "gap": layout.Gap},
		"scope":         scopeInfo(a.viewer),
	}, a.cache())
}

func scopeInfo(v Viewer) map[string]any {
	if v.Scope.All {
		return map[string]any{"all": true}
	}
	if v.Scope.Strict {
		// A link's boundary is chosen by its publisher and is not secret.
		return map[string]any{"all": false, "strict": true, "namespaces": len(v.Scope.Namespaces), "names": v.Scope.Namespaces}
	}
	return map[string]any{"all": false, "namespaces": len(v.Scope.Namespaces)}
}

func (s *Server) variables(w http.ResponseWriter, r *http.Request, a *access) {
	label := r.PathValue("label")
	var variable *v1alpha1.Variable
	for i := range a.d.Spec.Variables {
		if a.d.Spec.Variables[i].Label == label {
			variable = &a.d.Spec.Variables[i]
		}
	}
	if variable == nil {
		writeError(w, http.StatusNotFound, "notfound", "No such variable.")
		return
	}
	p, err := s.params(r, a.d, 800)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	values, err := s.variableValues(r.Context(), a.viewer, s.expand(r.Context(), a.d), *variable, p)
	if err != nil {
		writeError(w, http.StatusBadGateway, frame.ErrUpstream, err.Error())
		return
	}
	if values == nil {
		values = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"label": label, "values": values}, a.cache())
}
