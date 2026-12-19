package server

import (
	"context"
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/prom"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

type alertInput struct {
	Selector string `json:"selector"`
	Metric   string `json:"metric,omitempty"`
	Job      string `json:"job,omitempty"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
}
type alertRule struct {
	prom.Rule
	Group  string       `json:"group"`
	File   string       `json:"file"`
	Inputs []alertInput `json:"inputs"`
}

// alertRules uses the loaded inventory, not ALERTS, which omits inactive rules.
// Raw evaluator expressions may cross tenant boundaries: only a viewer with
// cluster-wide data access can inspect or execute these input checks.
func (s *Server) alertRules(w http.ResponseWriter, r *http.Request, a *access) {
	if !a.viewer.Scope.All {
		writeError(w, http.StatusForbidden, "forbidden", "Rule inventory and input checks require cluster-wide data access.")
		return
	}
	ref, err := s.promRef(nil, v1alpha1.SourceReference(a.d.Spec.PrometheusRef, a.d.Spec.DataSourceRef))
	if err != nil {
		writeError(w, 400, "configuration", err.Error())
		return
	}
	src, err := s.Registry.Source(r.Context(), ref)
	if err != nil {
		writeError(w, 502, "upstream", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	groups, err := src.Client.Rules(ctx)
	if err != nil {
		writeError(w, 502, "upstream", err.Error())
		return
	}
	now := time.Now()
	cache := map[string]alertInput{}
	out := []alertRule{}
	for _, group := range groups {
		for _, rule := range group.Rules {
			if rule.Type != "alerting" {
				continue
			}
			if name := r.URL.Query().Get("alertname"); name != "" && rule.Name != name {
				continue
			}
			row := alertRule{Rule: rule, Group: group.Name, File: group.File, Inputs: []alertInput{}}
			inputs, parseErr := ruleInputs(rule.Query)
			if parseErr != nil {
				row.Inputs = append(row.Inputs, alertInput{Status: "unknown", Reason: parseErr.Error()})
			}
			for _, input := range inputs {
				if input.Status != "unchecked" {
					row.Inputs = append(row.Inputs, input)
					continue
				}
				if checked, ok := cache[input.Selector]; ok {
					row.Inputs = append(row.Inputs, checked)
					continue
				}
				// Bound a refresh's work even with a large rule inventory.
				if len(cache) >= 256 || ctx.Err() != nil {
					input.Status, input.Reason = "unknown", "Input check budget exhausted; try the alert detail view."
				} else {
					result, warnings, e := src.Client.Query(ctx, "count("+input.Selector+")", now)
					switch {
					case e != nil:
						input.Status, input.Reason = "unknown", e.Error()
					case len(warnings) > 0:
						input.Status, input.Reason = "unknown", strings.Join(warnings, "; ")
					case len(result) == 0:
						input.Status = "missing"
					default:
						input.Status = "present"
					}
				}
				cache[input.Selector] = input
				row.Inputs = append(row.Inputs, input)
			}
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, 200, map[string]any{"rules": out, "at": now, "prometheus": ref.SourcePath()}, "private, no-store")
}

// ruleInputs preserves exact matchers, range windows, offsets and @ modifiers.
// It checks selectors rather than the alert result: a false threshold is empty.
func ruleInputs(query string) ([]alertInput, error) {
	expr, err := parser.NewParser(parser.Options{}).ParseExpr(query)
	if err != nil {
		return nil, fmt.Errorf("parse rule: %w", err)
	}
	out := []alertInput{}
	seen := map[string]bool{}
	parser.Inspect(expr, func(n parser.Node, path []parser.Node) error {
		vs, ok := n.(*parser.VectorSelector)
		if !ok {
			return nil
		}
		selector := vs.String()
		metric, job := vs.Name, ""
		for _, matcher := range vs.LabelMatchers {
			if matcher.Type != labels.MatchEqual {
				continue
			}
			switch matcher.Name {
			case "__name__":
				metric = matcher.Value
			case "job":
				job = matcher.Value
			}
		}
		status := "unchecked"
		reason := ""
		for _, ancestor := range path {
			if call, ok := ancestor.(*parser.Call); ok && (call.Func.Name == "absent" || call.Func.Name == "absent_over_time") {
				status = "intentional"
			}
			if matrix, ok := ancestor.(*parser.MatrixSelector); ok && matrix.VectorSelector == vs {
				selector = "present_over_time(" + matrix.String() + ")"
			}
			if _, ok := ancestor.(*parser.SubqueryExpr); ok && status != "intentional" {
				status, reason = "unknown", "Input is evaluated inside a subquery; its time context needs a separate check."
			}
		}
		key := selector + "/" + status
		if !seen[key] {
			out = append(out, alertInput{Selector: selector, Metric: metric, Job: job, Status: status, Reason: reason})
			seen[key] = true
		}
		return nil
	})
	return out, nil
}
