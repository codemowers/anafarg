package catalog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/prom"
)

func fakePrometheus(t *testing.T) *prom.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/query":
			if strings.Contains(r.URL.Query().Get("query"), "__name__") {
				w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[
					{"metric":{"__name__":"up","job":"kubelet"},"value":[1,"1"]},
					{"metric":{"__name__":"up","job":"monitoring/node-exporter"},"value":[1,"1"]},
					{"metric":{"__name__":"ALERTS"},"value":[1,"1"]}]}}`))
				return
			}
			w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		case "/api/v1/status/config":
			w.Write([]byte(`{"status":"success","data":{"yaml":"global:\n  external_labels:\n    region: x\n"}}`))
		case "/api/v1/targets":
			w.Write([]byte(`{"status":"success","data":{"activeTargets":[]}}`))
		default:
			w.Write([]byte(`{"status":"success","data":{}}`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := prom.New(srv.URL, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTenancyScopesEveryJob(t *testing.T) {
	ctx := context.Background()
	client := fakePrometheus(t)

	c, err := Discover(ctx, client, func(context.Context) (string, bool, error) { return "namespace", true, nil })
	if err != nil {
		t.Fatal(err)
	}
	for name, j := range c.Jobs {
		if j.TenantLabel != "namespace" || j.TenancyUnknown {
			t.Fatalf("job %s: every job is scoped by the enforced label, got %+v", name, j)
		}
	}
	if f, ok := c.Family("", "ALERTS"); !ok || f.Kind != KindState || c.Jobs[""].TenantLabel != "namespace" {
		t.Fatal("jobless alert rules must be discovered and tenant scoped")
	}
	if !c.NamespaceEnforced || len(c.Warnings) != 0 {
		t.Fatalf("enforced Prometheus: %+v", c.Warnings)
	}

	c, _ = Discover(ctx, client, func(context.Context) (string, bool, error) { return "namespace", false, nil })
	if c.NamespaceEnforced || len(c.Warnings) == 0 || c.Jobs["kubelet"].TenantLabel != "namespace" {
		t.Fatal("an unenforcing Prometheus is still scoped, with a warning")
	}

	c, _ = Discover(ctx, client, func(context.Context) (string, bool, error) { return "", false, errors.New("forbidden") })
	if !c.Jobs["kubelet"].TenancyUnknown {
		t.Fatal("an unreadable Prometheus resource must fail closed")
	}

	c, _ = Discover(ctx, client, nil)
	if c.Jobs["kubelet"].TenantLabel != "" || c.Jobs["kubelet"].TenancyUnknown {
		t.Fatal("without Kubernetes there is no tenancy")
	}
}
