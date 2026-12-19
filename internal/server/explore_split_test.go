package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/catalog"
)

func TestExplorerSplitsBeforeHistogramPooling(t *testing.T) {
	s, _ := newTestServer(t)
	var mu sync.Mutex
	var queries []string
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		reply := func(data any) { _ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data}) }
		switch r.URL.Path {
		case "/api/v1/status/config":
			reply(map[string]string{"yaml": "global: {}"})
		case "/api/v1/targets":
			reply(map[string]any{"activeTargets": []any{map[string]any{"labels": map[string]string{"job": "radio"}, "scrapePool": "podMonitor/monitoring/radio/0"}}})
		case "/api/v1/metadata":
			reply(map[string]any{"power_dbfs": []any{map[string]string{"type": "histogram"}}})
		case "/api/v1/labels":
			reply([]string{"__name__", "job", "channel"})
		case "/api/v1/label/channel/values":
			// Deliberately unordered; selected values must also be enforced by
			// the split handler, independently of discovery caching.
			reply([]string{"10", "2", "1"})
		case "/api/v1/query":
			if strings.Contains(r.Form.Get("query"), "__name__") {
				reply(map[string]any{"resultType": "vector", "result": []any{map[string]any{"metric": map[string]string{"job": "radio", "__name__": "power_dbfs_bucket"}, "value": []any{1, "1"}}}})
			} else {
				reply(map[string]any{"resultType": "vector", "result": []any{}})
			}
		case "/api/v1/query_range":
			query := r.Form.Get("query")
			mu.Lock()
			queries = append(queries, query)
			mu.Unlock()
			value := 0
			for _, channel := range []int{1, 2, 10} {
				if strings.Contains(query, `channel="`+strconv.Itoa(channel)+`"`) {
					value = channel
				}
			}
			at, _ := strconv.ParseFloat(r.Form.Get("end"), 64)
			reply(map[string]any{"resultType": "matrix", "result": []any{
				map[string]any{"metric": map[string]string{"le": "-50"}, "values": [][]any{{at, strconv.Itoa(value)}}},
				map[string]any{"metric": map[string]string{"le": "+Inf"}, "values": [][]any{{at, strconv.Itoa(value * 2)}}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer prom.Close()
	s.Registry = &catalog.Registry{Resolver: catalog.StaticResolver{s.DefaultPrometheus.String(): prom.URL}, Timeout: time.Second}
	base := "/api/v1/sources/Prometheus/monitoring/prometheus/explore?job=radio&family=power_dbfs&agg=sum&split=channel"
	code, body := status(t, s.Handler(), base)
	if code != 200 {
		t.Fatalf("%d: %s", code, body)
	}
	var result panelResponse
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 3 {
		t.Fatalf("expected three channel heatmaps: %s", body)
	}
	for i, channel := range []int{1, 2, 10} {
		group := result.Groups[i]
		if group.Frame.Error != nil || group.Frame.Heatmap == nil {
			t.Fatalf("invalid group: %+v", group.Frame)
		}
		if group.Frame.Title != "channel="+strconv.Itoa(channel) || group.Frame.Heatmap.Rates[0][0] != float64(channel) {
			t.Fatalf("histograms must remain separate and naturally ordered: %+v", group.Frame)
		}
		if !strings.Contains(group.Queries[0], `job="radio"`) || !strings.Contains(group.Queries[0], `channel="`+strconv.Itoa(channel)+`"`) {
			t.Fatalf("every group requires exact job and channel matchers: %v", group.Queries)
		}
	}
	mu.Lock()
	count := len(queries)
	mu.Unlock()
	if count != 3 {
		t.Fatalf("must not evaluate an extra pooled overview: %v", queries)
	}
	code, body = status(t, s.Handler(), base+"&var-channel=2")
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if code != 200 || len(result.Groups) != 1 || result.Groups[0].Frame.Title != "channel=2" {
		t.Fatalf("selected-channel filter lost: %s", body)
	}
	for _, split := range []string{"job", "__name__", "le", "channel,node"} {
		code, _ := status(t, s.Handler(), strings.Replace(base, "split=channel", "split="+split, 1))
		if code != 400 {
			t.Fatalf("invalid split %s: status %d", split, code)
		}
	}
}
