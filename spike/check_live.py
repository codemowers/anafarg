#!/usr/bin/env python3
"""Exercise the local spike against a live forwarded Prometheus."""

import argparse
import json
import urllib.parse
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8787")
    args = parser.parse_args()

    def get(path, **params):
        with urllib.request.urlopen(args.url + path + "?" + urllib.parse.urlencode(params), timeout=90) as response:
            return json.load(response)

    catalog = get("/api/catalog")
    assert catalog["providers"], "No providers discovered"
    print(f"Catalog: {len(catalog['providers'])} providers, {catalog['targets']} scrape targets, {len(catalog['unsupported'])} unsupported metric/job entries")
    cases = [
        ("node", "monitoring/node-exporter", "node_cpu_seconds_total", "rate"),
        ("container", "kubelet", "container_memory_usage_bytes", "line"),
        ("container", "kubelet", "container_health_state", "state"),
        ("apiserver", "apiserver", "apiserver_request_duration_seconds", "heatmap"),
        ("kube", "kube-state-metrics", "kube_pod_status_phase", "state"),
        ("node", "monitoring/node-exporter", "node_uname_info", "info"),
        ("", "monitoring/node-exporter", "smartmon_attr_raw_value[temperature_celsius]", "line"),
        ("", "monitoring/node-exporter", "smartmon_attr_raw_value[power_on_hours]", "line"),
        ("", "monitoring/node-exporter", "nvme_data_units_written_total", "rate"),
        ("", "monitoring/node-exporter", "nvme_data_units_read_total", "rate"),
    ]
    for prefix, job, metric, expected in cases:
        provider = next(p for p in catalog["providers"] if p["prefix"] == prefix and p["job"] == job)
        detail = get("/api/provider", id=provider["id"])
        assert any(m["name"] == metric for m in detail["metrics"]), metric
        chart = get("/api/chart", id=provider["id"], metric=metric, range=900)
        assert chart["type"] == expected, chart
        assert chart["series"] or chart["buckets"], f"No samples for {metric}"
        assert 'job="' + job + '"' in chart["query"], chart["query"]
        print(f"{expected}: {metric}; {len(chart['series']) or len(chart['buckets'])} series/bands; {len(detail['sources'])} attributed sources")
        if metric == 'container_health_state':
            assert chart['stateEncoding'] == 'numeric'
            assert chart['metric']['state']['values']['-1']['name'] == 'No health check'
        if metric in ('nvme_data_units_written_total', 'nvme_data_units_read_total'):
            assert chart['metric']['unit'] == 'bytes'
            assert chart['metric']['normalization']['factor'] == 512000
            assert chart['query'].endswith('* 512000')
        if metric.startswith("smartmon_attr_raw_value["):
            assert '__name__="smartmon_attr_raw_value"' in chart["query"]
            assert all(row["metric"]["name"] == chart["metric"]["attribute"] for row in chart["series"])
            assert chart["metric"]["unit"] in ("hours", "celsius")
        if prefix == "container":
            assert detail["sources"], "No container sources attributed"
            assert all(t["path"] == "/metrics/cadvisor" for t in detail["sources"]), detail["sources"]
            labels = get("/api/labels", id=provider["id"])
            assert "demo" in labels["values"]["namespace"], "demo namespace not discovered"
            filtered = get("/api/chart", id=provider["id"], metric=metric, range=900, namespace="demo")
            assert filtered["series"], "No demo namespace samples"
            assert all(s["metric"].get("namespace") == "demo" for s in filtered["series"])
            print("Label discovery and demo namespace filter: passed")
    for prefix, metric, info_name in [
        ("", "smartmon_attr_raw_value[temperature_celsius]", "smartmon_device_info"),
        ("node", "node_cpu_seconds_total", "node_uname_info"),
    ]:
        provider = next(p for p in catalog["providers"] if p["prefix"] == prefix and p["job"] == "monitoring/node-exporter")
        params = dict(id=provider["id"], metric=metric, range=900)
        candidates = get("/api/joins", **params)
        plan = next(p for p in candidates["candidates"] if p["metric"] == info_name)
        assert plan["eligible"], plan
        plain = get("/api/chart", **params)
        enriched = get("/api/chart", **params, info=info_name)
        assert enriched["enrichment"]["eligible"], enriched["enrichment"]
        if plain["end"] != enriched["end"]:
            plain = get("/api/chart", **params)
        # Same query, identities, and values: only metadata is attached.
        assert plain["query"] == enriched["query"]
        assert [(r["metric"],r.get("values"),r.get("value")) for r in plain["series"]] == [(r["metric"],r.get("values"),r.get("value")) for r in enriched["series"]]
        assert any(r.get("info") for r in enriched["series"])
        print(f"Info join: {info_name}; keys {plan['keys']}; {plan['matched']}/{plan['entities']} entities matched; adds {plan['addedLabels']}")
    print("Live checks passed")


if __name__ == "__main__":
    main()
