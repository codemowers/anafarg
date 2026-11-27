package server

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/render"
	"log/slog"
	"net/http"
	"time"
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
	case "render.png":
		img := render.FrameImage(fr, width, height, floatParam(r, "scale", 1, 1, 2), o)
		w.Header().Set("Content-Type", "image/png")
		w.Write(render.PNG(img))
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
	case "dashboard.json", "dashboard.svg", "dashboard.png", "dashboard.jpg":
	case "stream.mjpeg":
		s.mjpeg(w, r, a)
		return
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
	case "dashboard.png":
		img := render.DashboardImage(model, width, floatParam(r, "height", 0, 0, 4320), floatParam(r, "scale", 1, 1, 2), o)
		w.Header().Set("Content-Type", "image/png")
		w.Write(render.PNG(img))
	case "dashboard.jpg":
		img := render.DashboardImage(model, width, floatParam(r, "height", 0, 0, 4320), 1, o)
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(render.JPEG(img, 88))
	}
}

// mjpeg streams JPEG frames as multipart/x-mixed-replace. Every frame
// re-resolves and re-authorizes the dashboard, so deleting a link or
// dashboard, or revoking access, ends the stream within one interval plus
// the authorization cache lifetime.
func (s *Server) mjpeg(w http.ResponseWriter, r *http.Request, a *access) {
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		writeError(w, http.StatusServiceUnavailable, frame.ErrLimit, "Too many active streams.")
		return
	}
	interval := 5 * time.Second
	if d, err := time.ParseDuration(a.d.Spec.Time.UpdateInterval); err == nil && d > interval {
		interval = d
	}
	if d, err := time.ParseDuration(r.URL.Query().Get("interval")); err == nil && d >= 2*time.Second && d <= 10*time.Minute {
		interval = d
	}
	width := floatParam(r, "width", 1280, 320, 1920)
	height := floatParam(r, "height", 0, 0, 1080)
	flusher, _ := w.(http.Flusher)
	const boundary = "anafargframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("--" + boundary + "\r\n"))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		current := a
		if a.public {
			var status int
			current, status, _ = s.resolveDisplay(r)
			if current == nil {
				slog.Info("stream revoked", "status", status)
				return
			}
		} else {
			id, err := s.Auth.Identify(r)
			if err != nil {
				return
			}
			ok, err := s.Authz.Allowed(r.Context(), id, authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterDashboards, Name: a.d.Name, Verb: "get"})
			if err != nil || !ok {
				return
			}
			d, exists := s.Store.Dashboard(a.d.Name)
			if !exists {
				return
			}
			next := *a
			next.d = d
			current = &next
			if current.viewer, err = s.viewerFor(r.Context(), id); err != nil {
				return
			}
		}
		model, err := s.dashboardModel(r, current, width)
		if err != nil {
			return
		}
		img := render.DashboardImage(model, width, height, 1, s.options(r))
		data := render.JPEG(img, 85)
		fmt.Fprintf(w, "Content-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(data))
		w.Write(data)
		// Writing the next boundary immediately makes browsers show the
		// frame now rather than when the next one starts.
		if _, err := w.Write([]byte("\r\n--" + boundary + "\r\n")); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
