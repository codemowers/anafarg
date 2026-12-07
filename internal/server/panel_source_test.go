package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardPanelSource(t *testing.T) {
	s, upstream := newTestServer(t)
	for _, tc := range []struct {
		path       string
		status     int
		kind, name string
	}{
		{"/api/v1/dashboards/private/panels/cpu/source", 200, "ClusterChart", "cpu"},
		{"/api/v1/dashboards/private/source", 200, "ClusterDashboard", "private"},
		{"/api/v1/dashboards/private/panels/missing/source", 404, "", ""},
		{"/public/-/lab/panels/cpu/source", 404, "", ""},
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
		if w.Code != 200 {
			continue
		}
		var source map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &source); err != nil {
			t.Fatal(err)
		}
		if source["kind"] != tc.kind || source["name"] != tc.name {
			t.Fatalf("wrong source: %+v", source)
		}
		if tc.kind == "ClusterChart" && !strings.Contains(source["yaml"], "node_cpu_seconds_total") {
			t.Fatal("chart metric missing")
		}
	}
	if len(upstream.queries) != 0 {
		t.Fatal("source fetched chart data")
	}
}
