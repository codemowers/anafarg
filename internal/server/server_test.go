package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/linktoken"
	"github.com/codemowers/anafarg/internal/store"
)

var linkKey = []byte(strings.Repeat("k", 32))

const resources = `
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterChart
metadata: {name: cpu}
spec:
  metric: {job: node, name: node_cpu_seconds_total}
  aggregate: {op: sum, by: [node]}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterChart
metadata: {name: pods}
spec:
  metric: {job: kubelet, name: container_cpu_usage_seconds_total}
  aggregate: {op: sum, by: [pod]}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: private}
spec:
  layout: {stack: [{chartRef: cpu}]}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: team}
spec:
  sharing: {namespaced: true}
  variables: [{label: namespace, required: true}]
  layout: {stack: [{chartRef: cpu}, {chartRef: pods}]}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboardLink
metadata: {name: lab}
spec:
  dashboardRef: {name: private}
  access: {mode: public}
  scope: {all: true}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboardLink
metadata: {name: wall, uid: uid-wall}
spec:
  dashboardRef: {name: private}
  scope: {all: true}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboardLink
metadata: {name: scoped, uid: uid-scoped}
spec:
  dashboardRef: {name: team}
  scope: {namespaces: [team-a]}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: DashboardLink
metadata: {name: share, namespace: team-a, uid: uid-share}
spec:
  dashboardRef: {name: team}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: DashboardLink
metadata: {name: pub, namespace: team-a}
spec:
  dashboardRef: {name: team}
  access: {mode: public}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: DashboardLink
metadata: {name: steal, namespace: team-a, uid: uid-steal}
spec:
  dashboardRef: {name: private}
`

func linkToken(kind, uid string) string { return linktoken.Token(linkKey, kind, uid, "") }

type fakePrometheus struct {
	mu      sync.Mutex
	queries []string
}

func (f *fakePrometheus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	reply := func(data any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data})
	}
	switch r.URL.Path {
	case "/api/v1/status/config":
		reply(map[string]string{"yaml": "global:\n  external_labels:\n    cluster: lab\n"})
	case "/api/v1/targets":
		reply(map[string]any{"activeTargets": []map[string]any{
			{"labels": map[string]string{"job": "node"}, "scrapePool": "podMonitor/monitoring/node/0", "scrapeInterval": "30s"},
			{"labels": map[string]string{"job": "kubelet"}, "scrapePool": "serviceMonitor/monitoring/kubelet/0", "scrapeInterval": "30s"},
		}})
	case "/api/v1/metadata":
		reply(map[string]any{
			"node_cpu_seconds_total":            []map[string]string{{"type": "counter", "unit": "seconds"}},
			"container_cpu_usage_seconds_total": []map[string]string{{"type": "counter", "unit": "seconds"}},
		})
	case "/api/v1/labels":
		if strings.Contains(strings.Join(r.Form["match[]"], ","), "container_") {
			reply([]string{"__name__", "job", "namespace", "pod"})
			return
		}
		reply([]string{"__name__", "job", "node", "mode"})
	case "/api/v1/query":
		reply(map[string]any{"resultType": "vector", "result": []map[string]any{
			{"metric": map[string]string{"__name__": "node_cpu_seconds_total", "job": "node"}, "value": []any{1, "1"}},
			{"metric": map[string]string{"__name__": "container_cpu_usage_seconds_total", "job": "kubelet"}, "value": []any{1, "1"}},
		}})
	case "/api/v1/query_range":
		f.mu.Lock()
		f.queries = append(f.queries, r.Form.Get("query"))
		f.mu.Unlock()
		now := float64(time.Now().Unix())
		reply(map[string]any{"resultType": "matrix", "result": []map[string]any{
			{"metric": map[string]string{"node": "a"}, "values": [][]any{{now - 60, "0.5"}, {now, "0.7"}}},
		}})
	default:
		http.NotFound(w, r)
	}
}

func newTestServer(t *testing.T) (*Server, *fakePrometheus) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(resources), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if errs := st.Errors(); len(errs) > 0 {
		t.Fatal(errs)
	}
	fp := &fakePrometheus{}
	promSrv := httptest.NewServer(fp)
	t.Cleanup(promSrv.Close)
	a, err := auth.New(context.Background(), auth.Config{Mode: auth.ModeAnonymous})
	if err != nil {
		t.Fatal(err)
	}
	ref := v1alpha1.ObjectRef{Namespace: "monitoring", Name: "prometheus"}
	return &Server{
		Store:             st,
		Registry:          &catalog.Registry{Resolver: catalog.StaticResolver{ref.String(): promSrv.URL}, Timeout: 5 * time.Second},
		Engine:            engine.New(engine.Limits{MaxSeries: 100, MaxPoints: 11000}),
		Auth:              a,
		Authz:             authz.New(context.Background(), nil),
		DefaultPrometheus: &ref,
		LinkKey:           linkKey,
		UI:                fstest.MapFS{"index.html": {Data: []byte("<html>")}, "embed.js": {}, "legacy.js": {}},
	}, fp
}

func status(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestDisplayAccess(t *testing.T) {
	s, fp := newTestServer(t)
	main, display := s.Handler(), s.DisplayHandler()
	wall := linkToken(v1alpha1.KindClusterDashboardLink, "uid-wall")
	share := linkToken(v1alpha1.KindDashboardLink, "uid-share")
	steal := linkToken(v1alpha1.KindDashboardLink, "uid-steal")
	rotated := linktoken.Token(linkKey, v1alpha1.KindClusterDashboardLink, "uid-wall", "1")
	cases := []struct {
		h    http.Handler
		path string
		code int
	}{
		{display, "/public/-/lab/dashboard.json", 200},
		{display, "/public/-/lab/meta", 200},
		{display, "/public/-/private/dashboard.json", 404},
		{display, "/public/-/wall/dashboard.json", 404},
		{display, "/public/team-a/pub/meta", 200},
		{display, "/public/team-b/pub/meta", 404},
		{display, "/d/" + wall + "/dashboard.json", 200},
		{display, "/d/" + wall + "/dashboard.png?width=640", 200},
		{display, "/d/" + share + "/meta", 200},
		{display, "/d/" + share + "/panels/pods?var-namespace=team-b", 400},
		{display, "/d/" + steal + "/meta", 403},
		{display, "/d/" + rotated + "/dashboard.json", 404},
		{display, "/d/" + strings.Repeat("x", 16) + "/dashboard.json", 404},
		{display, "/d/" + wall[:15] + "/dashboard.json", 404},
		{display, "/api/v1/dashboards", 404},
		{display, "/api/v1/charts/cpu", 404},
		{main, "/api/v1/dashboards/private/meta", 200},
		{main, "/api/v1/dashboards/private/panels/cpu?w=600", 200},
		{main, "/api/v1/dashboards/missing/meta", 404},
		{main, "/api/v1/charts/cpu/render.svg", 200},
		{main, "/api/v1/dashboards/private/panels/cpu?var-node=a", 400},
		{main, "/api/v1/links", 200},
	}
	for _, c := range cases {
		if code, body := status(t, c.h, c.path); code != c.code {
			t.Errorf("%s: got %d, want %d: %s", c.path, code, c.code, body)
		}
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if len(fp.queries) == 0 {
		t.Fatal("no range queries reached Prometheus")
	}
	cat := &catalog.Catalog{Jobs: map[string]*catalog.Job{"node": {Name: "node"}, "kubelet": {Name: "kubelet"}}}
	for _, q := range fp.queries {
		if err := compile.Check(q, cat, compile.Scope{All: true}); err != nil {
			t.Errorf("query sent without job scope: %s: %v", q, err)
		}
	}
}

func panelFrame(t *testing.T, h http.Handler, path string) *frame.Frame {
	t.Helper()
	code, body := status(t, h, path)
	if code != 200 {
		t.Fatalf("%s: %d %s", path, code, body)
	}
	var resp panelResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Frame
}

func TestNamespaceLinkBoundary(t *testing.T) {
	for _, base := range []string{
		"/d/" + linkToken(v1alpha1.KindDashboardLink, "uid-share"),
		"/d/" + linkToken(v1alpha1.KindClusterDashboardLink, "uid-scoped"),
		"/public/team-a/pub",
	} {
		s, fp := newTestServer(t)
		h := s.DisplayHandler()
		// The node chart crosses the boundary: forbidden, never queried.
		if fr := panelFrame(t, h, base+"/panels/cpu?w=600"); fr.Error == nil || fr.Error.Kind != frame.ErrForbidden {
			t.Fatalf("%s: node chart must be forbidden: %+v", base, fr.Error)
		}
		fp.mu.Lock()
		if len(fp.queries) != 0 {
			t.Fatalf("%s: a forbidden chart reached Prometheus: %v", base, fp.queries)
		}
		fp.mu.Unlock()
		// The pod chart is shown, with the exact namespace matcher.
		if fr := panelFrame(t, h, base+"/panels/pods?w=600"); fr.Error != nil {
			t.Fatalf("%s: pod chart failed: %+v", base, fr.Error)
		}
		fp.mu.Lock()
		for _, q := range fp.queries {
			if !strings.Contains(q, `namespace=~"team-a"`) {
				t.Errorf("%s: query lacks the exact namespace matcher: %s", base, q)
			}
		}
		fp.mu.Unlock()
		code, body := status(t, h, base+"/meta")
		if code != 200 || !strings.Contains(body, `"pinned":true`) {
			t.Errorf("%s: namespace variable must be pinned: %s", base, body)
		}
	}
}

func TestLinksAPI(t *testing.T) {
	s, _ := newTestServer(t)
	_, body := status(t, s.Handler(), "/api/v1/links?dashboard=team")
	var resp struct {
		Links []struct {
			Name, Path, Error string
		} `json:"links"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, l := range resp.Links {
		paths[l.Name] = l.Path
		if l.Error != "" {
			t.Errorf("%s: %s", l.Name, l.Error)
		}
	}
	want := map[string]string{
		"scoped": "/d/" + linkToken(v1alpha1.KindClusterDashboardLink, "uid-scoped"),
		"share":  "/d/" + linkToken(v1alpha1.KindDashboardLink, "uid-share"),
		"pub":    "/public/team-a/pub",
	}
	for name, path := range want {
		if paths[name] != path {
			t.Errorf("%s: path %q, want %q", name, paths[name], path)
		}
	}
	if len(paths) != len(want) {
		t.Errorf("unexpected links: %v", paths)
	}
}

func TestPanelFrame(t *testing.T) {
	s, _ := newTestServer(t)
	code, body := status(t, s.Handler(), "/api/v1/dashboards/private/panels/cpu?w=600&h=280")
	if code != 200 {
		t.Fatal(code, body)
	}
	var resp panelResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Frame.Error != nil || len(resp.Frame.Lines) != 1 || !strings.HasPrefix(resp.SVG, "<svg") {
		t.Fatalf("unexpected panel: %+v", resp.Frame)
	}
	if strings.Contains(resp.SVG, "<script") {
		t.Fatal("SVG must not contain scripts")
	}
}

func TestExplorer(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	for path, want := range map[string]int{
		"/api/v1/prometheus": 200,
		"/api/v1/prometheus/monitoring/prometheus/catalog":                                                              200,
		"/api/v1/prometheus/monitoring/prometheus/explore?job=node&family=node_cpu_seconds_total":                       200,
		"/api/v1/prometheus/monitoring/prometheus/explore?job=node&family=node_cpu_seconds_total&agg=sum&by=node&top=3": 200,
		"/api/v1/prometheus/monitoring/prometheus/explore?job=other&family=node_cpu_seconds_total":                      403,
		"/api/v1/prometheus/monitoring/prometheus/explore?job=node&family=node_cpu_seconds_total&agg=bogus":             200,
		"/api/v1/prometheus/monitoring/prometheus/explore/labels?job=node":                                              200,
	} {
		code, body := status(t, h, path)
		if code != want {
			t.Errorf("%s: %d, want %d: %s", path, code, want, body)
		}
		if strings.Contains(path, "agg=bogus") && !strings.Contains(body, "aggregate.op") {
			t.Errorf("invalid aggregation must render a configuration error: %s", body)
		}
	}
}

func TestSelectedTimeParams(t *testing.T) {
	s := &Server{MaxRange: 24 * time.Hour}
	for _, tc := range []struct {
		query string
		valid bool
	}{
		{"range=30s&end=2026-11-22T12:00:00Z", true},
		{"range=30s", false}, {"range=1h&end=invalid", false},
		{"range=1h&end=0001-01-01T00:00:00Z", false},
		{"range=14s&end=2026-11-22T12:00:00Z", false},
		{"range=25h&end=2026-11-22T12:00:00Z", false},
	} {
		r := httptest.NewRequest("GET", "/?"+tc.query, nil)
		p, err := s.params(r, nil, 1000)
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.query, err)
		}
		if tc.valid && (!p.Fixed || p.Now.Format(time.RFC3339) != "2026-11-22T12:00:00Z") {
			t.Fatalf("not fixed: %+v", p)
		}
	}
}

func TestLinkStatus(t *testing.T) {
	s, fp := newTestServer(t)
	s.PublicURL = "https://anafarg.example"
	got := map[string]v1alpha1.LinkStatus{}
	for _, l := range s.links().all {
		got[l.Name] = s.LinkStatus(context.Background(), l)
	}
	share := got["share"]
	if share.URL != "https://anafarg.example/d/"+linkToken(v1alpha1.KindDashboardLink, "uid-share")+"/" {
		t.Errorf("share URL: %q", share.URL)
	}
	if share.Charts != "1/2" || len(share.Forbidden) != 1 || share.Forbidden[0].ID != "cpu" || share.Conditions[0].Reason != "PartiallyForbidden" {
		t.Errorf("share status: %+v", share)
	}
	if w := got["wall"]; w.Charts != "1/1" || w.Conditions[0].Status != "True" || w.Conditions[0].Reason != "Published" {
		t.Errorf("wall status: %+v", w)
	}
	if st := got["steal"]; st.Conditions[0].Status != "False" || st.Conditions[0].Reason != "NotShareable" {
		t.Errorf("steal status: %+v", st)
	}
	if p := got["pub"]; p.URL != "https://anafarg.example/public/team-a/pub/" {
		t.Errorf("pub URL: %q", p.URL)
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if len(fp.queries) != 0 {
		t.Errorf("status must not query data: %v", fp.queries)
	}
}
