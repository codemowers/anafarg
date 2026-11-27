package catalog

import (
	"testing"

	"github.com/codemowers/anafarg/internal/prom"
)

func TestPoolMonitor(t *testing.T) {
	for pool, want := range map[string]string{
		"serviceMonitor/prometheus-operator/prometheus-operator-kube-p-kubelet/1": "serviceMonitor/prometheus-operator/prometheus-operator-kube-p-kubelet",
		"podMonitor/monitoring/node-exporter/0":                                   "podMonitor/monitoring/node-exporter",
		"probe/monitoring/router-1":                                               "probe/monitoring/router-1",
		"scrapeConfig/monitoring/static":                                          "scrapeConfig/monitoring/static",
		"kubernetes-pods":                                                         "",
	} {
		got, _ := PoolMonitor(pool)
		if got != want {
			t.Errorf("PoolMonitor(%q) = %q, want %q", pool, got, want)
		}
	}
}

func TestInfer(t *testing.T) {
	names := map[string]bool{"http_seconds_bucket": true, "http_seconds_sum": true, "http_seconds_count": true}
	meta := map[string][]prom.Metadata{"x_total": {{Type: "counter"}}, "temp_celsius": {{Type: "gauge"}}}
	cases := map[string]string{
		"http_seconds":           KindHeatmap,
		"x_total":                KindRate,
		"temp_celsius":           KindLine,
		"node_uname_info":        KindInfo,
		"kube_pod_status_phase":  KindState,
		"container_health_state": KindState,
		"ALERTS":                 KindState,
		"ALERTS_FOR_STATE":       KindLine,
		"mystery":                KindUnsupported,
	}
	for name, want := range cases {
		if got := Infer("j", name, names, meta).Kind; got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	if f := Infer("j", "nvme_data_units_written_total", nil, nil); f.Scale != 512000 || f.Unit != "bytes" {
		t.Errorf("nvme scale %+v", f)
	}
	if FamilyName("http_seconds_bucket", names, nil) != "http_seconds" {
		t.Error("histogram components fold into their family")
	}
}

func TestAlertFamilies(t *testing.T) {
	for _, metadata := range []map[string][]prom.Metadata{nil, {
		"ALERTS": {{Type: "gauge"}}, "ALERTS_FOR_STATE": {{Type: "gauge"}},
	}} {
		alerts := Infer("j", "ALERTS", nil, metadata)
		if alerts.Kind != KindState || alerts.StateLabel != "alertstate" {
			t.Fatalf("alert state decoding: %+v", alerts)
		}
		active := Infer("j", "ALERTS_FOR_STATE", nil, metadata)
		if active.Kind != KindLine || !active.Timestamp || !active.Activity || active.Runtime || active.Unit != "seconds" {
			t.Fatalf("alert activation timestamp: %+v", active)
		}
	}
}

func TestInferUnits(t *testing.T) {
	cases := map[string]struct{ kind, unit string }{
		"request_duration_milliseconds_bucket": {KindUnsupported, "milliseconds"},
		"duration_seconds_count":               {KindLine, "seconds"},
		"node_network_receive_bytes_total":     {KindRate, "bytes"},
		"rpc_calls_count":                      {KindUnsupported, ""},
		"fan_speed_hertz":                      {KindUnsupported, "hertz"},
		"node_boot_time_seconds":               {KindLine, "seconds"},
	}
	for name, want := range cases {
		f := Infer("j", name, nil, nil)
		if f.Kind != want.kind || f.Unit != want.unit {
			t.Errorf("%s: %s/%q, want %s/%q", name, f.Kind, f.Unit, want.kind, want.unit)
		}
	}
	meta := map[string][]prom.Metadata{"duration_seconds_count": {{Type: "counter"}}}
	if f := Infer("j", "duration_seconds_count", nil, meta); f.Kind != KindRate || f.Unit != "" {
		t.Errorf("a counted _count is dimensionless: %+v", f)
	}
	if f := Infer("j", "node_boot_time_seconds", nil, nil); !f.Timestamp {
		t.Error("_time_seconds gauges are timestamps")
	}
}
