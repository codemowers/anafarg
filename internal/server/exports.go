package server

import (
	"net/http"
	"time"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/render"
)

func (s *Server) writeFrame(w http.ResponseWriter, r *http.Request, fr *frame.Frame, file string, width, height float64, cache string) {
	o := s.options(r)
	w.Header().Set("Cache-Control", cache)
	switch file {
	case "render.svg":
		svg, _ := render.FrameSVG(fr, width, height, o, "")
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Write(svg)
	case "frame.json":
		writeJSON(w, http.StatusOK, fr, cache)
	default:
		writeError(w, http.StatusNotFound, "notfound", "Unknown output.")
	}
}

func (s *Server) dashboardModel(r *http.Request, a *access, width float64) (*render.Dashboard, error) {
	p, err := s.params(r, a.d, width)
	if err != nil {
		return nil, err
	}
	e := s.expand(r.Context(), a.d)
	s.resolveRepeats(r.Context(), a.viewer, e, p)
	frames := s.EvalDashboard(r.Context(), a.viewer, e, p, nil)
	return s.RenderModel(e, frames, p), nil
}

func (s *Server) dashboardFile(w http.ResponseWriter, r *http.Request, a *access) {
	file := r.PathValue("file")
	width := floatParam(r, "width", 1280, 320, 3840)
	switch file {
	case "dashboard.json", "dashboard.svg":
	default:
		writeError(w, http.StatusNotFound, "notfound", "Unknown output.")
		return
	}
	model, err := s.dashboardModel(r, a, width)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	o := s.options(r)
	w.Header().Set("Cache-Control", a.cache())
	w.Header().Set("X-Anafarg-Evaluated", time.Now().UTC().Format(time.RFC3339))
	switch file {
	case "dashboard.json":
		writeJSON(w, http.StatusOK, model, a.cache())
	case "dashboard.svg":
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Write(render.DashboardSVG(model, width, o))
	}
}
