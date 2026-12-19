package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMetricExploreRejectsCoordinateRender(t *testing.T) {
	s, _ := newTestServer(t)
	for _, mode := range []string{"map", "map3d"} {
		code, body := status(t, s.Handler(), "/api/v1/sources/Prometheus/monitoring/prometheus/explore?job=node&family=node_cpu_seconds_total&render="+mode+"&latitude=lat&longitude=lon")
		if code != http.StatusBadRequest || !strings.Contains(body, "Chart CRD") {
			t.Fatalf("%s: %d %s", mode, code, body)
		}
	}
}

func TestCoordinateSamplingPreservesTrajectoryContinuity(t *testing.T) {
	step := geoStep(2*time.Hour, 500*time.Millisecond)
	if step > time.Second {
		t.Fatalf("viewport must not coarsen coordinate samples: %s", step)
	}
	step = geoStep(24*time.Hour, 500*time.Millisecond)
	if 24*time.Hour/step > 10000 {
		t.Fatalf("query exceeds sample bound: %s", step)
	}
	if geoStep(time.Minute, 15*time.Second) != 15*time.Second {
		t.Fatal("source minimum not respected")
	}
}
