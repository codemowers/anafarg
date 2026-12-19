package prom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLongLabelValuesUsesGET(t *testing.T) {
	selectors := []string{}
	for i := 0; i < 30; i++ {
		selectors = append(selectors, fmt.Sprintf(`packets_total{job="recordings",revision="%064d"}`, i))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("label-values must use GET, got %s", r.Method)
			w.WriteHeader(405)
			return
		}
		if len(r.URL.Query()["match[]"]) != 30 {
			t.Errorf("lost selector alternatives")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"success","data":["run-a"]}`)
	}))
	defer server.Close()
	client, err := New(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	values, err := client.LabelValues(context.Background(), "source_directory", []string{strings.Join(selectors, " or ")}, time.Unix(1797674400, 0), time.Unix(1797674500, 0))
	if err != nil || len(values) != 1 || values[0] != "run-a" {
		t.Fatalf("values %v error %v", values, err)
	}
}
