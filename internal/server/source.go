package server

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/authz"
	"go.yaml.in/yaml/v3"
)

// Source contains the declarative resource, without Kubernetes bookkeeping.
func writeSource(w http.ResponseWriter, kind, name string, spec any) {
	doc := struct {
		APIVersion string            `json:"apiVersion"`
		Kind       string            `json:"kind"`
		Metadata   map[string]string `json:"metadata"`
		Spec       any               `json:"spec"`
	}{v1alpha1.Group + "/" + v1alpha1.Version, kind, map[string]string{"name": name}, spec}
	raw, err := json.Marshal(doc)
	var node yaml.Node
	if err == nil {
		err = yaml.Unmarshal(raw, &node)
	}
	var block func(*yaml.Node)
	block = func(n *yaml.Node) {
		n.Style = 0
		for _, child := range n.Content {
			block(child)
		}
	}
	block(&node)
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err == nil {
		err = enc.Encode(&node)
	}
	if err == nil {
		err = enc.Close()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "source", "Resource source could not be encoded.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "kind": kind, "yaml": out.String()}, "private, no-store")
}

func (s *Server) listCharts(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	type item struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description,omitempty"`
	}
	out := []item{}
	for _, c := range s.Store.Charts() {
		allowed, err := s.Authz.Allowed(r.Context(), id, authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterCharts, Name: c.Name, Verb: "get"})
		if err != nil {
			s.authorizeErr(w, err)
			return
		}
		if allowed {
			out = append(out, item{Name: c.Name, Title: c.Spec.Title, Description: c.Spec.Description})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"charts": out}, "private, no-store")
}

// panelSource resolves the chart selected within its dashboard, including
// inline/repeated panels, without evaluating that chart's Prometheus queries.
func (s *Server) panelSource(w http.ResponseWriter, r *http.Request, a *access) {
	expanded := s.expand(r.Context(), a.d)
	id := r.PathValue("id")
	if expanded.Panels[id] == nil {
		params, err := s.params(r, a.d, 800)
		if err != nil {
			writeError(w, http.StatusBadRequest, "configuration", err.Error())
			return
		}
		s.resolveRepeats(r.Context(), a.viewer, expanded, params)
	}
	pn := expanded.Panels[id]
	if pn == nil || pn.Spec == nil {
		writeError(w, http.StatusNotFound, "notfound", "No such panel.")
		return
	}
	name, spec := id, *pn.Spec
	if pn.ChartRef != "" {
		if chart, ok := s.Store.Chart(pn.ChartRef); ok {
			name, spec = chart.Name, chart.Spec
		}
	} else if v1alpha1.SourceReference(spec.PrometheusRef, spec.DataSourceRef) == nil {
		if pn.Ref.SourceKind() == "Prometheus" {
			spec.PrometheusRef = &pn.Ref
		} else {
			spec.DataSourceRef = &pn.Ref
		}
	}
	writeSource(w, v1alpha1.KindClusterChart, name, spec)
}
