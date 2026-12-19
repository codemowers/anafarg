package server

import (
	"errors"
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/layout"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/render"
	"net/http"
	"strings"
)

type panelResponse struct {
	LabelSyntax map[string]string `json:"labelSyntax,omitempty"`
	Groups      []panelResponse   `json:"groups,omitempty"`
	MoreGroups  int               `json:"moreGroups,omitempty"`
	Details     *panelDetails     `json:"details,omitempty"`
	QueryTokens [][]queryToken    `json:"queryTokens,omitempty"`
	Queries     []string          `json:"queries,omitempty"`
	ID          string            `json:"id"`
	SVG         string            `json:"svg"`
	Geometry    render.Geometry   `json:"geometry"`
	Frame       *frame.Frame      `json:"frame"`
}

func (s *Server) evalPanel(r *http.Request, a *access, id string, width float64) (*frame.Frame, *Expanded, evalParams, error) {
	p, err := s.params(r, a.d, width)
	if err != nil {
		return nil, nil, p, err
	}
	e := s.expand(r.Context(), a.d)
	s.resolveRepeats(r.Context(), a.viewer, e, p)
	if _, ok := e.Panels[id]; !ok {
		return nil, e, p, errNoPanel
	}
	frames := s.EvalDashboard(r.Context(), a.viewer, e, p, []string{id})
	return frames[id], e, p, nil
}

var errNoPanel = errors.New("no such panel")

func (s *Server) panel(w http.ResponseWriter, r *http.Request, a *access) {
	width := floatParam(r, "w", 640, 160, 3840)
	height := floatParam(r, "h", layout.DefaultHeight, layout.CollapsedHeight, 2160)
	fr, expanded, params, err := s.evalPanel(r, a, r.PathValue("id"), width)
	if errors.Is(err, errNoPanel) {
		writeError(w, http.StatusNotFound, "notfound", "No such panel.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	response := s.panelResult(r, fr, width, height, "p"+sanitizeID(fr.ID))
	if pn := expanded.Panels[r.PathValue("id")]; pn != nil && pn.Spec != nil && r.URL.Query().Get("split") != "" {
		bound := params
		bound.Vars = map[string][]string{}
		for k, v := range params.Vars {
			bound.Vars[k] = v
		}
		for k, v := range pn.Bindings {
			bound.Vars[k] = v
		}
		style := panel.Style{ColorBy: a.d.Spec.ColorBy, Colors: a.d.Spec.Colors}
		response = s.chartDetailResult(r, a.viewer, pn.Spec, pn.Ref, style, bound, fr, width, height, "p"+sanitizeID(fr.ID))
	}
	if pn := expanded.Panels[r.PathValue("id")]; pn != nil && pn.Spec != nil {
		response.LabelSyntax = pn.Spec.LabelSyntax
	}
	writeJSON(w, http.StatusOK, response, a.cache())
}

func sanitizeID(id string) string {
	var b strings.Builder
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func (s *Server) panelFile(w http.ResponseWriter, r *http.Request, a *access) {
	file := r.PathValue("file")
	if file != "render.svg" && file != "frame.json" {
		writeError(w, http.StatusNotFound, "notfound", "Unknown output.")
		return
	}
	width := floatParam(r, "width", 640, 160, 3840)
	height := floatParam(r, "height", layout.DefaultHeight, 120, 2160)
	fr, _, _, err := s.evalPanel(r, a, r.PathValue("id"), width)
	if errors.Is(err, errNoPanel) {
		writeError(w, http.StatusNotFound, "notfound", "No such panel.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	s.writeFrame(w, r, fr, file, width, height, a.cache())
}

// chart serves a standalone ClusterChart for embedders.
func (s *Server) chart(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	allowed, err := s.Authz.Allowed(r.Context(), id, authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterCharts, Name: name, Verb: "get"})
	if err != nil {
		s.authorizeErr(w, err)
		return
	}
	if !allowed {
		writeError(w, http.StatusForbidden, frame.ErrForbidden, fmt.Sprintf("You may not get ClusterChart %q.", name))
		return
	}
	c, exists := s.Store.Chart(name)
	if !exists {
		writeError(w, http.StatusNotFound, "notfound", fmt.Sprintf("ClusterChart %q does not exist.", name))
		return
	}
	if r.PathValue("file") == "source" {
		writeSource(w, v1alpha1.KindClusterChart, c.Name, c.Spec)
		return
	}
	v, err := s.viewerFor(r.Context(), id)
	if err != nil {
		s.authorizeErr(w, err)
		return
	}
	file := r.PathValue("file")
	width := floatParam(r, "w", floatParam(r, "width", 640, 160, 3840), 160, 3840)
	height := floatParam(r, "h", floatParam(r, "height", layout.DefaultHeight, 120, 2160), 120, 2160)
	p, err := s.params(r, nil, width)
	if err != nil {
		writeError(w, http.StatusBadRequest, frame.ErrConfig, err.Error())
		return
	}
	spec := c.Spec
	if spec.Title == "" {
		spec.Title = name
	}
	ref, err := s.promRef(v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef), nil)
	var fr *frame.Frame
	if err != nil {
		fr = errorFrame(name, spec.Title, frame.ErrConfig, err.Error(), p.Now)
	} else {
		fr = s.EvalChart(r.Context(), v, name, &spec, ref, panel.Style{}, p)
	}
	if file != "" {
		s.writeFrame(w, r, fr, file, width, height, "private, no-store")
		return
	}
	response := s.chartDetailResult(r, v, &spec, ref, panel.Style{}, p, fr, width, height, "c"+sanitizeID(name))
	response.LabelSyntax = spec.LabelSyntax
	writeJSON(w, http.StatusOK, response, "private, no-store")
}
