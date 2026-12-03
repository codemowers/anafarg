package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
)

func TestRuleInputs(t *testing.T) {
	for _, tc := range []struct {
		expr     string
		want     []string
		statuses []string
	}{
		{`rate(requests_total{job="api",code=~"5.."}[5m]) / rate(requests_total{job="api"}[5m]) > .05`, []string{`present_over_time(requests_total{code=~"5..",job="api"}[5m])`, `present_over_time(requests_total{job="api"}[5m])`}, []string{"unchecked", "unchecked"}},
		{`absent(up{job="api"}) or up{job="api"} == 0`, []string{`up{job="api"}`, `up{job="api"}`}, []string{"intentional", "unchecked"}},
		{`absent_over_time(up[10m])`, []string{`present_over_time(up[10m])`}, []string{"intentional"}},
		{`foo offset 1h + foo offset 1h`, []string{`foo offset 1h`}, []string{"unchecked"}},
		{`vector(1)`, nil, nil},
		{`max_over_time((foo > 0)[1h:1m])`, []string{`foo`}, []string{"unknown"}},
	} {
		got, err := ruleInputs(tc.expr)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: %+v", tc.expr, got)
		}
		for i := range got {
			if got[i].Selector != tc.want[i] || got[i].Status != tc.statuses[i] {
				t.Fatalf("%s: %+v", tc.expr, got)
			}
		}
	}
}

func TestAlertInputMetricLinks(t *testing.T) {
	inputs, err := ruleInputs(`rate(http_requests_total{job="api"}[5m]) / {__name__="requests_total"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || inputs[0].Metric != "http_requests_total" || inputs[0].Job != "api" || inputs[1].Metric != "requests_total" || inputs[1].Job != "" {
		t.Fatalf("metric link identities: %+v", inputs)
	}
}

func TestAlertRulesAudit(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/rules" {
			w.Write([]byte(`{"status":"success","data":{"groups":[{"name":"g","file":"rules.yml","rules":[{"type":"alerting","name":"Inactive","state":"inactive","health":"ok","query":"missing > 1"},{"type":"alerting","name":"Partial","query":"partial > 1"},{"type":"alerting","name":"Absent","query":"absent(missing)"},{"type":"alerting","name":"Present","query":"up == 0"},{"type":"recording","name":"recorded","query":"up"}]}]}}`))
			return
		}
		calls++
		expr := r.URL.Query().Get("query")
		switch {
		case strings.Contains(expr, "missing"):
			w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		case strings.Contains(expr, "partial"):
			w.Write([]byte(`{"status":"success","warnings":["store unavailable"],"data":{"resultType":"vector","result":[]}}`))
		default:
			w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"1"]}]}}`))
		}
	}))
	defer upstream.Close()
	ref := v1alpha1.ObjectRef{Namespace: "monitoring", Name: "prometheus"}
	s := &Server{Registry: &catalog.Registry{Resolver: catalog.StaticResolver{ref.String(): upstream.URL}, Timeout: time.Second}, DefaultPrometheus: &ref}
	a := &access{d: &v1alpha1.ClusterDashboard{}, viewer: Viewer{Scope: compile.Scope{All: true}}}
	w := httptest.NewRecorder()
	s.alertRules(w, httptest.NewRequest("GET", "/", nil), a)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var out struct {
		Rules []alertRule `json:"rules"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rules) != 4 || calls != 3 {
		t.Fatalf("rules=%d queries=%d", len(out.Rules), calls)
	}
	statuses := map[string]string{}
	for _, rule := range out.Rules {
		statuses[rule.Name] = rule.Inputs[0].Status
	}
	for name, want := range map[string]string{"Inactive": "missing", "Partial": "unknown", "Absent": "intentional", "Present": "present"} {
		if statuses[name] != want {
			t.Fatalf("%s: %s", name, statuses[name])
		}
	}
	// Authorization must stop even the inventory read, before any upstream query.
	a.viewer.Scope.All = false
	w = httptest.NewRecorder()
	s.alertRules(w, httptest.NewRequest("GET", "/", nil), a)
	if w.Code != 403 || calls != 3 {
		t.Fatal("scoped viewer reached rules")
	}
	// Detail requests inspect only the requested alert.
	a.viewer.Scope.All = true
	w = httptest.NewRecorder()
	s.alertRules(w, httptest.NewRequest("GET", "/?alertname=Inactive", nil), a)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Rules) != 1 {
		t.Fatal(w.Body.String())
	}
}
