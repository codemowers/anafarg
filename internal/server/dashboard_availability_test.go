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
metadata: {name: aaa-application}
spec:
  title: AAA Application
  layout:
    stack:
      - id: application
        chart:
          metric: {job: application, name: application_memory_bytes}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: optional-application}
spec:
  layout:
    stack:
      - id: usage
        chart:
          series:
            - {job: node, name: node_cpu_seconds_total}
            - {job: application, name: application_memory_bytes, optional: true}
---
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboard
metadata: {name: repeat-application}
spec:
  layout:
    stack:
      - id: application
        repeat:
          by: node
          source: {job: application, name: application_memory_bytes}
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
          metric: {job: batch/workers, name: worker_tasks_total}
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
			if len(d.MissingJobs) != 1 || !((d.MissingJobs[0] == "application" && (d.Name == "aaa-application" || d.Name == "repeat-application")) || (d.Name == "historical-workers" && d.MissingJobs[0] == "batch/workers")) {
				t.Fatalf("wrong missing dependencies: %+v", d)
			}
		} else if seenMissing {
			t.Fatalf("available dashboards must precede missing-job dashboards: %s", body)
		}
	}
	if !seenMissing {
		t.Fatal("absent application must be reported")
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
