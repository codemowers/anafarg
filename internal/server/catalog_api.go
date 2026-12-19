package server

import (
	"context"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"net/http"
	"slices"
	"strings"
)

// catalog lists discovered jobs and families. In rbac mode a job is listed
// only when the caller may get every monitor that scrapes it.
func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	ref := sourcePathRef(r)
	if ref.SourceKind() != "Prometheus" && !s.sourceReadable(r.Context(), id, ref) {
		writeError(w, http.StatusForbidden, frame.ErrForbidden, "source unavailable")
		return
	}
	src, err := s.Registry.Source(r.Context(), ref)
	if err != nil {
		writeError(w, http.StatusNotFound, "notfound", err.Error())
		return
	}
	var cat *catalog.Catalog
	if r.URL.Query().Get("refresh") == "1" {
		cat, err = src.Refresh(r.Context())
	} else {
		cat, err = src.Catalog(r.Context())
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, frame.ErrUpstream, err.Error())
		return
	}
	viewer, err := s.viewerFor(r.Context(), id)
	if err != nil {
		s.authorizeErr(w, err)
		return
	}
	datasets := visibleDatasets(cat.Datasets, viewer.Scope)
	if src.IsArchive() {
		selected, _, err := archiveSelection(src, cat, viewer.Scope, evalParams{Dataset: r.URL.Query().Get("dataset")})
		if err != nil {
			writeError(w, http.StatusForbidden, frame.ErrForbidden, err.Error())
			return
		}
		cat = selected
	}
	type jobOut struct {
		*catalog.Job
		Families []*catalog.Family `json:"families"`
	}
	jobs := []jobOut{}
	for name, j := range cat.Jobs {
		if !s.jobReadable(r.Context(), id, j) {
			continue
		}
		out := jobOut{Job: j}
		for _, f := range cat.Families[name] {
			out.Families = append(out.Families, f)
		}
		slices.SortFunc(out.Families, func(a, b *catalog.Family) int { return strings.Compare(a.Name, b.Name) })
		jobs = append(jobs, out)
	}
	slices.SortFunc(jobs, func(a, b jobOut) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"prometheusExternalURL": s.externalPrometheus(ref), "externalLabels": cat.ExternalLabels, "jobs": jobs, "at": cat.At, "warnings": cat.Warnings, "datasets": datasets, "archive": src.IsArchive()}, "private, no-store")
}

func (s *Server) monitorReadable(ctx context.Context, id *auth.Identity, key string) bool {
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return false
	}
	ok, err := s.Authz.Allowed(ctx, id, authz.Attributes{Group: "monitoring.coreos.com", Resource: monitorResources[parts[0]], Namespace: parts[1], Name: parts[2], Verb: "get"})
	return err == nil && ok
}
