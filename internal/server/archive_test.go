package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/store"
)

func TestFiniteDatasetDefaultsAndSubsecondQuery(t *testing.T) {
	const start = int64(1784973600125)
	seenQuery := ""
	seenStep := ""
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog":
			json.NewEncoder(w).Encode(map[string]any{"schema": "anafarg.archive-catalog.v1", "datasets": []catalog.Dataset{{ID: "rev", Labels: map[string]string{"recording_id": "capture", "revision": "rev"}, Namespace: "team-a", Filename: "recording.csv", StartMS: start, EndMS: start + 2000, MinStepMS: 500, Channels: []catalog.ArchiveChannel{{Metric: "temperature_celsius", Unit: "celsius", Help: "Temperature"}}}}})
		case "/api/v1/labels":
			json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": []string{"namespace", "job", "recording_id", "revision"}})
		case "/api/v1/query_range":
			seenQuery = r.URL.Query().Get("query")
			seenStep = r.URL.Query().Get("step")
			if r.URL.Query().Get("max_source_resolution") != "0s" {
				t.Error("native resolution not requested")
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{map[string]any{"metric": map[string]string{"job": "recordings", "namespace": "team-a"}, "values": [][]any{{float64(start) / 1000, "20"}, {float64(start+500) / 1000, "21"}, {float64(start+1000) / 1000, "22"}}}}}})
		default:
			http.Error(w, "unexpected scrape metadata request", 404)
		}
	}))
	defer upstream.Close()
	dir := t.TempDir()
	resource := `apiVersion: anafarg.codemowers.io/v1alpha1
kind: DataSource
metadata: {namespace: team-a, name: recording}
spec:
  prometheus: {url: "` + upstream.URL + `"}
  tenancy: {namespaceLabel: namespace}
  query: {minStep: 500ms}
  archive: {catalogURL: "` + upstream.URL + `/catalog", job: recordings}
`
	if err := os.WriteFile(filepath.Join(dir, "source.yaml"), []byte(resource), 0600); err != nil {
		t.Fatal(err)
	}
	fs, err := store.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.Errors()) > 0 {
		t.Fatal(fs.Errors())
	}
	s := &Server{Registry: &catalog.Registry{DataSources: fs, Timeout: time.Second}, Engine: engine.New(engine.Limits{MaxPoints: 1000, MaxSeries: 100})}
	ref := api.ObjectRef{Kind: api.KindDataSource, Namespace: "team-a", Name: "recording"}
	spec := &api.ChartSpec{Metric: &api.FamilyRef{Job: "recordings", Name: "temperature_celsius"}}
	f := s.EvalChart(context.Background(), Viewer{Scope: compile.Scope{All: true}}, "temp", spec, ref, panel.Style{}, evalParams{Now: time.Now(), Range: time.Hour, Width: 1000})
	if f.Error != nil {
		t.Fatalf("frame error %+v", f.Error)
	}
	if seenStep != "0.5" || !strings.Contains(seenQuery, `revision="rev"`) || !strings.Contains(seenQuery, `namespace="team-a"`) || !strings.Contains(seenQuery, `recording_id="capture"`) {
		t.Fatalf("query not pinned: %s step %s", seenQuery, seenStep)
	}
	if f.Recording == nil || f.Recording.Dataset != "" || f.Recording.Start != start || f.Recording.End != start+2000 {
		t.Fatalf("missing finite recording metadata: %+v", f.Recording)
	}
	if f.End > start+2000 || f.End < start {
		t.Fatalf("did not use recorded bounds: %d", f.End)
	}
	if StepFor(time.Second, 1000) != 15*time.Second || StepForMinimum(time.Second, 1000, 500*time.Millisecond) != 500*time.Millisecond {
		t.Fatal("source minimum changed normal scrape semantics")
	}
	denied := s.EvalChart(context.Background(), Viewer{Scope: compile.Scope{Namespaces: []string{"other"}}}, "temp", spec, ref, panel.Style{}, evalParams{Now: time.Now(), Range: time.Hour, Width: 1000})
	if denied.Error == nil || denied.Error.Kind != "forbidden" {
		t.Fatalf("foreign namespace read: %+v", denied)
	}
}

func TestArchiveAllSelectionsAndLabels(t *testing.T) {
	const start = int64(1784973600000)
	entries := []catalog.Dataset{
		{ID: "one", Namespace: "team-a", LabelNames: []string{"capture", "revision", "source_directory", "namespace"}, Labels: map[string]string{"capture": "one", "revision": "a", "source_directory": "run-a"}, StartMS: start, EndMS: start + 1000, MinStepMS: 1, Channels: []catalog.ArchiveChannel{{Metric: "temperature_celsius"}}},
		{ID: "two", Namespace: "team-a", LabelNames: []string{"capture", "revision", "source_directory", "namespace"}, Labels: map[string]string{"capture": "two", "revision": "b", "source_directory": "run-b"}, StartMS: start + 3000, EndMS: start + 5000, MinStepMS: 1, Channels: []catalog.ArchiveChannel{{Metric: "temperature_celsius"}}},
		{ID: "private", Namespace: "secret", Labels: map[string]string{"capture": "private", "revision": "z"}, StartMS: start, EndMS: start + 9000, MinStepMS: 1, Channels: []catalog.ArchiveChannel{{Metric: "temperature_celsius"}}},
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"schema": "anafarg.archive-catalog.v1", "datasets": entries})
	}))
	defer upstream.Close()
	dir := t.TempDir()
	resource := `apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDataSource
metadata: {name: archives}
spec:
  prometheus: {url: "` + upstream.URL + `"}
  tenancy: {namespaceLabel: namespace}
  archive: {catalogURL: "` + upstream.URL + `", job: recordings}
`
	if err := os.WriteFile(filepath.Join(dir, "source.yaml"), []byte(resource), 0600); err != nil {
		t.Fatal(err)
	}
	fs, err := store.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	registry := &catalog.Registry{DataSources: fs, Timeout: time.Second}
	src, err := registry.Source(context.Background(), api.ObjectRef{Kind: api.KindClusterDataSource, Name: "archives"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := src.Catalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	scope := compile.Scope{Namespaces: []string{"team-a"}}
	for _, tc := range []struct {
		selection string
		count     int
		end       int64
	}{{"", 2, start + 5000}, {"two", 1, start + 5000}} {
		selected, p, err := archiveSelection(src, cat, scope, evalParams{Dataset: tc.selection})
		if err != nil {
			t.Fatal(err)
		}
		if len(selected.Datasets) != tc.count || p.Now.UnixMilli() != tc.end || !p.Fixed {
			t.Fatalf("bad bounds/selection: %+v %+v", selected.Datasets, p)
		}
		spec := &api.ChartSpec{Metric: &api.FamilyRef{Job: "recordings", Name: "temperature_celsius"}}
		req := &compile.Request{Catalog: selected, Spec: spec, Scope: scope, Step: time.Millisecond}
		plan, err := compile.Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		selector, err := compile.Selector(req, "recordings", "temperature_celsius")
		if err != nil {
			t.Fatal(err)
		}
		job, err := compile.JobSelector(selected, scope, "recordings")
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{plan.Queries[0].Expr, selector, job} {
			if strings.Contains(query, `capture="private"`) {
				t.Fatalf("private recording leaked: %s", query)
			}
			if tc.count == 2 && (!strings.Contains(query, `capture="one"`) || !strings.Contains(query, `revision="a"`) || !strings.Contains(query, `capture="two"`) || !strings.Contains(query, `revision="b"`) || !strings.Contains(query, " or ")) {
				t.Fatalf("lost exact selector union: %s", query)
			}
		}
	}
	selected, bounds, err := archiveSelection(src, cat, scope, evalParams{Vars: map[string][]string{"source_directory": {"run-b"}}})
	if err != nil || len(selected.Datasets) != 1 || selected.Datasets[0].ID != "two" || bounds.Now.UnixMilli() != start+5000 || bounds.Range != 2*time.Second {
		t.Fatalf("label bounds: %+v %+v %v", selected, bounds, err)
	}
	if _, _, err := archiveSelection(src, cat, scope, evalParams{Dataset: "private"}); err == nil {
		t.Fatal("accepted foreign recording")
	}
	if _, _, err := archiveSelection(src, cat, scope, evalParams{Dataset: "missing"}); err == nil {
		t.Fatal("accepted absent recording")
	}
}
