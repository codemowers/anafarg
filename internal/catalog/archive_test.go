package catalog

import (
	"context"
	"encoding/json"
	"github.com/codemowers/anafarg/internal/prom"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type sourceFixture struct{ d *api.DataSource }

func (s sourceFixture) DataSources() []*api.DataSource { return []*api.DataSource{s.d} }
func (s sourceFixture) DataSource(ref api.ObjectRef) (*api.DataSource, bool) {
	return s.d, ref.Name == s.d.Name && ref.Namespace == s.d.Namespace
}
func TestArchiveCatalogWithoutLiveScrapeAPIs(t *testing.T) {
	requests := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if r.URL.Path != "/catalog" {
			t.Error("queried a scrape endpoint", r.URL)
			http.Error(w, "unsupported", 404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-catalog-key" {
			t.Error("missing catalog credential")
		}
		json.NewEncoder(w).Encode(map[string]any{"schema": "anafarg.archive-catalog.v1", "datasets": []Dataset{{ID: "revision-1", Labels: map[string]string{"recording_id": "capture-1", "revision": "revision-1"}, Namespace: "team-a", Filename: "recording.csv", StartMS: 1784973600000, EndMS: 1784973605000, MinStepMS: 500, Channels: []ArchiveChannel{{Metric: "sensor_pressure_pascals", Unit: "pascal", Help: "Pressure"}}}, {ID: "private", Labels: map[string]string{"recording_id": "private", "revision": "private"}, Namespace: "other", StartMS: 1784973600000, EndMS: 1784973605000, MinStepMS: 500}}})
	}))
	defer upstream.Close()
	d := &api.DataSource{TypeMeta: metav1.TypeMeta{Kind: api.KindDataSource}, ObjectMeta: metav1.ObjectMeta{Name: "recordings", Namespace: "team-a"}, Spec: api.DataSourceSpec{Prometheus: api.PrometheusSource{URL: upstream.URL}, Tenancy: api.SourceTenancy{NamespaceLabel: "namespace"}, Query: api.SourceQuery{MinStep: "500ms"}, Archive: &api.ArchiveSource{CatalogURL: upstream.URL + "/catalog", Job: "recordings", BearerTokenSecretRef: &api.SecretRef{Name: "catalog", Key: "token"}}}}
	registry := &Registry{DataSources: sourceFixture{d}, Timeout: time.Second, SecretReader: func(_ context.Context, ref api.SecretRef) (string, error) {
		if ref.Namespace != "team-a" {
			t.Error("wrong credential namespace")
		}
		return "test-catalog-key", nil
	}}
	src, err := registry.Source(context.Background(), api.ObjectRef{Kind: api.KindDataSource, Namespace: "team-a", Name: "recordings"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := src.Catalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Datasets) != 1 || len(requests) != 1 {
		t.Fatalf("catalog was not namespace scoped: %+v", c)
	}
	f, ok := c.Family("recordings", "sensor_pressure_pascals")
	if !ok || f.Kind != KindLine || f.Unit != "pascals" {
		t.Fatalf("metadata lost: %+v", f)
	}
	if src.MinStep != 500*time.Millisecond {
		t.Fatal("wrong source step")
	}
	pinned := DatasetCatalog(c, c.Datasets[0])
	f, _ = pinned.Family("recordings", "sensor_pressure_pascals")
	if f.FixedLabels["revision"] != "revision-1" || f.FixedLabels["namespace"] != "team-a" {
		t.Fatal("missing immutable selectors")
	}
	if strings.Contains(src.catalog.Families["recordings"]["sensor_pressure_pascals"].FixedLabels["revision"], "revision") {
		t.Fatal("mutated shared catalog")
	}
}

func TestArchiveCatalogUsesGenericSelectorsAndTenantLabel(t *testing.T) {
	for _, tc := range []struct {
		name, schema string
		labels       map[string]string
		valid        bool
	}{
		{"generic", "anafarg.archive-catalog.v1", map[string]string{"capture": "one", "version": "2"}, true},
		{"tenant override", "anafarg.archive-catalog.v1", map[string]string{"tenant": "other"}, false},
		{"job override", "anafarg.archive-catalog.v1", map[string]string{"job": "other"}, false},
		{"metric override", "anafarg.archive-catalog.v1", map[string]string{"__name__": "other"}, false},
		{"invalid label", "anafarg.archive-catalog.v1", map[string]string{"bad-key": "one"}, false},
		{"empty selectors", "anafarg.archive-catalog.v1", nil, false},
		{"unknown schema", "unsupported.v1", map[string]string{"capture": "one"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"schema": tc.schema, "datasets": []Dataset{{ID: "opaque-id", Namespace: "team-a", Labels: tc.labels, Filename: "sensor.csv", StartMS: 1784973600000, EndMS: 1784973600500, MinStepMS: 500, Channels: []ArchiveChannel{{Metric: "temperature_celsius", Unit: "celsius"}}}}})
			}))
			defer upstream.Close()
			src := &Source{archive: &api.ArchiveSource{CatalogURL: upstream.URL, Job: "sensors"}, tenancy: fixedTenancy("tenant"), catalogHTTP: upstream.Client()}
			c, err := src.discoverArchive(context.Background())
			if !tc.valid {
				if err == nil {
					t.Fatal("accepted invalid catalog")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pinned := DatasetCatalog(c, c.Datasets[0])
			f, _ := pinned.Family("sensors", "temperature_celsius")
			if pinned.NamespaceLabel != "tenant" || f.FixedLabels["tenant"] != "team-a" || f.FixedLabels["capture"] != "one" || f.FixedLabels["version"] != "2" {
				t.Fatalf("lost generic selectors: %+v", f.FixedLabels)
			}
		})
	}
}

func TestArchiveExplicitCounterType(t *testing.T) {
	// Import metadata selects counter semantics; naming alone cannot make a
	// per-interval gauge into a cumulative counter.
	f := Infer("archive", "corrected_bits_total", map[string]bool{"corrected_bits_total": true}, map[string][]prom.Metadata{"corrected_bits_total": {{Type: "counter", Help: "Corrected bits since restart."}}})
	if f.Kind != KindRate {
		t.Fatalf("counter lost: %+v", f)
	}
}
