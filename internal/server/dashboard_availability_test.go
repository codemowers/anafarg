package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/store"
)

func TestDashboardListKeepsMissingJobs(t *testing.T) {
	s, _ := newTestServer(t)
	dir := t.TempDir()
	data := resources + `
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: aaa-gpu}
spec:
  title: AAA GPU
  layout:
    stack:
      - id: gpu
        chart:
          metric: {job: drm-exporter, name: drm_memory_used_bytes}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: optional-gpu}
spec:
  layout:
    stack:
      - id: usage
        chart:
          series:
            - {job: node, name: node_cpu_seconds_total}
            - {job: drm-exporter, name: drm_memory_used_bytes, optional: true}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: repeat-gpu}
spec:
  layout:
    stack:
      - id: gpu
        repeat:
          by: node
          source: {job: drm-exporter, name: drm_memory_used_bytes}
          stack:
            - id: usage
              chart:
                metric: {job: node, name: node_cpu_seconds_total}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: historical-workers}
spec:
  layout:
    stack:
      - id: workers
        chart:
          noData: {fallback: latest, maxLookback: 7d}
          metric: {job: agents/agent-workers, name: agent_worker_tokens_total}
`
	if err := os.WriteFile(filepath.Join(dir, "resources.yaml"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewFileStore(dir)
	if err != nil || len(st.Errors()) != 0 {
		t.Fatalf("invalid fixture: %v %+v", err, st)
	}
	s.Store = st
	code, body := status(t, s.Handler(), "/api/v1/dashboards")
	if code != 200 {
		t.Fatalf("listing: %d %s", code, body)
	}
	var response struct {
		Dashboards []struct {
			Name              string   `json:"name"`
			MissingJobs       []string `json:"missingJobs"`
			AvailabilityError string   `json:"availabilityError"`
		} `json:"dashboards"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Dashboards) != 6 {
		t.Fatalf("every installed dashboard must remain listed: %s", body)
	}
	seenMissing := false
	for _, d := range response.Dashboards {
		if d.AvailabilityError != "" {
			t.Fatalf("unexpected discovery error: %+v", d)
		}
		if len(d.MissingJobs) > 0 {
			seenMissing = true
			if len(d.MissingJobs) != 1 || d.MissingJobs[0] != "drm-exporter" || (d.Name != "aaa-gpu" && d.Name != "repeat-gpu") {
				t.Fatalf("wrong missing dependencies: %+v", d)
			}
		} else if seenMissing {
			t.Fatalf("available dashboards must precede missing-job dashboards: %s", body)
		}
	}
	if !seenMissing {
		t.Fatal("absent drm-exporter must be reported")
	}
}

func TestDashboardAvailabilityDiscoveryFailure(t *testing.T) {
	s, _ := newTestServer(t)
	d, ok := s.Store.Dashboard("private")
	if !ok {
		t.Fatal("missing fixture dashboard")
	}
	cache := map[v1alpha1.ObjectRef]catalogAvailability{
		*s.DefaultPrometheus: {err: errors.New("Prometheus is unreachable")},
	}
	missing, message := s.dashboardMissingJobs(context.Background(), d, cache)
	if len(missing) != 0 || message == "" {
		t.Fatalf("discovery failure must not claim that exporters are missing: jobs=%v message=%q", missing, message)
	}
}
