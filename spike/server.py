#!/usr/bin/env python3
"""Dependency-free Prometheus discovery spike. No authentication or ACLs."""

import argparse
import hashlib
import json
import logging
import math
import os
import re
import signal
import socket
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from http.client import RemoteDisconnected
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


LABELS = ("cluster", "region", "node", "instance", "namespace", "pod", "container")
PREFIXES = ("node", "container", "machine", "kube", "kubelet", "apiserver",
            "etcd", "go", "process", "prometheus", "promhttp", "rest_client",
            "coredns", "cilium", "envoy", "nginx", "redis", "redpanda", "loki")
LOG = logging.getLogger("anafarg")
JOIN_ENTITY_LABELS = ("namespace", "pod", "container", "uid", "node", "device", "disk", "mountpoint", "interface", "cpu")
JOIN_SCOPE_LABELS = ("cluster", "region")
JOIN_CANDIDATE_LIMIT = 32
JOIN_PLUMBING = {"__name__", "job", "instance", "endpoint", "metrics_path", "service", "prometheus", "prometheus_replica", "replica", "receive_replica"}
KNOWN_NUMERIC_STATES = {
    "container_health_state": {
        "encoding": "numeric",
        "source": "https://github.com/google/cadvisor/blob/master/lib/metrics/prometheus.go#L2429",
        "values": {
            "-1": {"name": "No health check", "color": "#64748b"},
            "0": {"name": "Starting / unhealthy", "color": "#f3bb68"},
            "1": {"name": "Healthy", "color": "#5de3bd"},
        },
        "note": "cAdvisor health checks: -1 = no health check, 0 = starting or unhealthy, 1 = healthy. This metric does not distinguish starting from unhealthy or replace Kubernetes readiness probes.",
    },
}
KNOWN_SCALES = {
    "nvme_data_units_written_total": {"factor": 512_000, "unit": "bytes", "title": "NVMe host bytes written"},
    "nvme_data_units_read_total": {"factor": 512_000, "unit": "bytes", "title": "NVMe host bytes read"},
}


class UpstreamError(Exception):
    def __init__(self, message, status=None):
        super().__init__(message)
        self.status = status


def quoted(value):
    return json.dumps(value, ensure_ascii=False)


def selector(name, job, filters=None):
    parts = [f"__name__={quoted(name)}", f"job={quoted(job)}"]
    parts.extend(f"{k}={quoted(v)}" for k, v in (filters or {}).items() if k in LABELS and v)
    return "{" + ",".join(parts) + "}"


def family(name, names, metadata):
    for suffix in ("_bucket", "_sum", "_count", "_created"):
        if name.endswith(suffix):
            base = name[:-len(suffix)]
            types = {x.get("type") for x in metadata.get(base, [])}
            if "histogram" in types or base + "_bucket" in names:
                return base
    return name


def infer(name, names, metadata):
    parent = name.rsplit("_", 1)[0] if name.endswith(("_sum", "_count", "_created")) else ""
    parent_entries = metadata.get(parent, [])
    parent_types = {entry.get("type") for entry in parent_entries} - {None, "unknown", "untyped"}
    summary_component = parent_types == {"summary"} and name.endswith(("_sum", "_count"))
    created_component = name.endswith("_created") and parent_types in ({"counter"}, {"summary"}, {"histogram"})
    entries = metadata.get(name, [])
    types = {x.get("type") for x in entries} - {None, "unknown", "untyped"}
    description_entries = entries or (parent_entries if summary_component or created_component else [])
    help_text = next((x.get("help", "") for x in description_entries if x.get("help")), "")
    unit = next((x.get("unit", "") for x in description_entries if x.get("unit")), "")
    if not unit:
        for ending, value in (("seconds", "seconds"), ("bytes", "bytes"), ("ratio", "ratio")):
            if re.search(r"_" + ending + r"(?:_summary)?(?:_total|_count|_sum)?$", name):
                unit = value
    result = {"name": name, "help": help_text, "unit": unit, "type": "unsupported", "basis": "", "reason": ""}
    if summary_component and name.endswith("_count"):
        unit = "observations"
    if created_component:
        unit = "seconds"
    result["unit"] = unit
    if len(types) > 1:
        result["reason"] = "Conflicting Prometheus metadata types: " + ", ".join(sorted(types))
    elif name + "_bucket" in names:
        result.update(type="heatmap", encoding="classic", basis="Classic histogram bucket family")
    elif types == {"histogram"}:
        result.update(type="heatmap", encoding="native", basis="Histogram metadata; native samples expected")
    elif created_component:
        result.update(type="line", timestamp=True, basis="Family creation timestamp; inherited parent metadata")
    elif summary_component and name.endswith("_count"):
        result.update(type="rate", basis="Summary observation counter; inherited parent metadata")
    elif summary_component and name.endswith("_sum"):
        if unit in {"seconds", "bytes"}:
            result.update(type="rate", basis="Nonnegative summary observation sum; rate of accumulated observations",
                          help=help_text + " Accumulated observation sum per second, not mean latency or a percentile.")
        else:
            result.update(type="line", basis="Cumulative summary observation sum; raw values (observations may be signed)")
    elif name.endswith("_info") or name.endswith("_labels") or name.endswith("_annotations"):
        result.update(type="info", basis="Information/label metric convention")
    elif types == {"counter"} or name.endswith("_total"):
        result.update(type="rate", basis="Counter metadata" if types == {"counter"} else "_total suffix")
    elif name.endswith("_count") and metadata.get(name[:-6], [{}])[0].get("type") == "summary":
        result.update(type="rate", basis="Summary observation counter")
    elif types == {"summary"}:
        result.update(type="line", basis="Exporter summary quantiles; series kept separate")
    elif name in KNOWN_NUMERIC_STATES:
        result.update(type="state", state=KNOWN_NUMERIC_STATES[name], basis="Documented exporter-specific numeric state mapping")
    elif re.search(r"_(?:status_phase|status_condition|state)$", name):
        result.update(type="state", basis="State-like name; requires labeled one-hot samples")
    elif types == {"gauge"} or name == "up" or name.startswith("scrape_"):
        result.update(type="line", basis="Gauge metadata" if types == {"gauge"} else "Prometheus scrape metric")
    elif unit:
        result.update(type="line", basis="Unit suffix suggests sampled numeric value; heuristic")
    else:
        result["reason"] = "No trustworthy type metadata or supported naming convention; needs an explicit recipe"
    if name in KNOWN_SCALES:
        normalization = KNOWN_SCALES[name]
        result.update(unit=normalization["unit"], title=normalization["title"], normalization=normalization,
                      help=help_text + " Normalized to bytes: each reported unit represents 1000 × 512 bytes; device-reported granularity is retained.")
    return result


def smart_attribute_metric(metric, attribute, count):
    """Split the polymorphic raw-value metric before applying any units."""
    known = {
        "temperature_celsius": ("Temperature", "celsius"),
        "airflow_temperature_cel": ("Airflow temperature", "celsius"),
        "power_on_hours": ("Power-on time", "hours"),
        "workload_minutes": ("Workload time", "minutes"),
        "current_pending_sector": ("Pending sectors", "sectors"),
        "offline_uncorrectable": ("Offline uncorrectable sectors", "sectors"),
        "reallocated_sector_ct": ("Reallocated sectors", "sectors"),
        "reallocated_event_count": ("Reallocation events", "events"),
        "udma_crc_error_count": ("UDMA CRC errors", "errors"),
        "spin_retry_count": ("Spin retries", "retries"),
        "load_cycle_count": ("Load cycles", "cycles"),
        "power_cycle_count": ("Power cycles", "cycles"),
        "start_stop_count": ("Start/stop cycles", "cycles"),
        "unsafe_shutdown_count": ("Unsafe shutdowns", "shutdowns"),
        "unexpect_power_loss_ct": ("Unexpected power losses", "events"),
        "percent_lifetime_remain": ("Lifetime remaining", "percent"),
    }
    result = {**metric, "name": f"smartmon_attr_raw_value[{attribute}]",
              "queryMetric": "smartmon_attr_raw_value", "fixedLabels": {"name": attribute},
              "attribute": attribute, "seriesCount": count,
              "basis": "SMART attribute name; separate raw-value chart per attribute"}
    if attribute in known:
        title, unit = known[attribute]
        result.update(title="SMART · " + title, type="line", unit=unit, reason="",
                      help=f"{attribute}: sampled raw value per disk; no automatic rate or failure threshold")
    else:
        result.update(type="unsupported", unit="", title="SMART · " + attribute,
                      reason="Vendor-specific SMART raw encoding or ambiguous unit; needs a device-specific recipe")
    return result


def info_join_plan(base_rows, info_rows, name, limited=False):
    """Infer and validate a same-exporter many-to-one metadata relationship."""
    left_keys = set().union(*(row["metric"] for row in base_rows))
    right_keys = set().union(*(row["metric"] for row in info_rows))
    shared = left_keys & right_keys
    keys = [key for key in (*JOIN_SCOPE_LABELS, "job", "instance", *JOIN_ENTITY_LABELS) if key in shared]
    added = sorted(right_keys - left_keys - JOIN_PLUMBING - set(JOIN_ENTITY_LABELS) - set(JOIN_SCOPE_LABELS))
    result = {"metric": name, "keys": keys, "addedLabels": added, "eligible": False,
              "matched": 0, "entities": 0, "ambiguous": 0, "unmatched": 0,
              "limited": limited, "reason": "", "coverage": 0}
    if not base_rows or not info_rows:
        result["reason"] = "No current chart series or fresh info samples"
        return result
    if not {"job", "instance"} <= shared:
        result["reason"] = "Cannot prove shared exporter identity (job + instance)"
        return result
    missing_scope = [label for label in JOIN_SCOPE_LABELS if label in left_keys | right_keys and label not in shared]
    if missing_scope:
        result["reason"] = "Cluster/region scope exists on only one side: " + ", ".join(missing_scope)
        return result
    extra_entities = (right_keys - left_keys) & set(JOIN_ENTITY_LABELS) - {"node"}
    if extra_entities:
        result["reason"] = "Info describes a finer/different entity: " + ", ".join(sorted(extra_entities))
        return result
    if limited:
        result["reason"] = "Info result was capped; uniqueness cannot be verified"
        return result
    if not added:
        result["reason"] = "No new descriptive labels to add"
        return result

    def identity(labels):
        return tuple(labels[k] for k in keys) if all(labels.get(k) for k in keys) else None

    index = defaultdict(set)
    for row in info_rows:
        key = identity(row["metric"])
        if key is not None:
            index[key].add(tuple((k, row["metric"][k]) for k in added if k in row["metric"]))
    entities = {identity(r["metric"]) for r in base_rows}
    valid_entities = entities - {None}
    matched = sum(len(index.get(key, ())) == 1 for key in valid_entities)
    ambiguous = sum(len(index.get(key, ())) > 1 for key in valid_entities)
    result.update(entities=len(valid_entities) + (None in entities), matched=matched, ambiguous=ambiguous,
                  unmatched=len(valid_entities) - matched - ambiguous + (None in entities))
    result["coverage"] = matched / result["entities"] if result["entities"] else 0
    if ambiguous:
        result["reason"] = "Conflicting info payloads for chart entities"
    elif matched:
        result.update(eligible=True, reason="Unique current metadata; coverage is for displayed chart entities")
    else:
        result["reason"] = "No matching entity keys"
    return result


def enrich_info_rows(base_rows, info_rows, plan):
    """Left enrichment: preserve samples/metric identity; attach metadata separately."""
    keys, added = plan["keys"], plan["addedLabels"]
    index = defaultdict(set)
    for row in info_rows:
        labels = row["metric"]
        if all(labels.get(k) for k in keys):
            index[tuple(labels[k] for k in keys)].add(tuple((k, labels[k]) for k in added if k in labels))
    enriched = []
    for row in base_rows:
        labels = row["metric"]
        key = tuple(labels[k] for k in keys) if all(labels.get(k) for k in keys) else None
        matches = index.get(key, set())
        status = "matched" if len(matches) == 1 else "ambiguous" if matches else "unmatched"
        enriched.append({**row, "info": dict(next(iter(matches))) if len(matches) == 1 else {}, "infoStatus": status})
    return enriched


def target_details(target):
    labels, discovered = target.get("labels", {}), target.get("discoveredLabels", {})
    url = urllib.parse.urlsplit(target.get("scrapeUrl", ""))
    node = (labels.get("node") or discovered.get("__meta_kubernetes_node_name")
            or discovered.get("__meta_kubernetes_pod_node_name")
            or discovered.get("__meta_kubernetes_endpoint_node_name")
            or discovered.get("__meta_kubernetes_endpointslice_endpoint_node_name", ""))
    pod = labels.get("pod") or discovered.get("__meta_kubernetes_pod_name", "")
    job = labels.get("job", "")
    # A kubelet or node exporter describes a node, even when packaged as a Pod.
    node_exporter = "node-exporter" in job or job == "kubelet"
    kind = "Node" if node_exporter or (node and not pod) else "Pod" if pod else "Unknown"
    return {"kind": kind, "identityBasis": "exporter job convention" if node_exporter else "Kubernetes target discovery" if node or pod else "not available",
            "node": node, "pod": pod, "namespace": labels.get("namespace") or discovered.get("__meta_kubernetes_namespace", ""),
            "instance": labels.get("instance", ""), "job": job,
            "scrapeUrl": target.get("scrapeUrl", ""), "host": url.hostname or "",
            "port": url.port or (443 if url.scheme == "https" else 80), "path": url.path,
            "scheme": url.scheme, "health": target.get("health", "unknown"),
            "error": target.get("lastError", ""), "lastScrape": target.get("lastScrape", ""),
            "scrapeInterval": target.get("scrapeInterval", ""), "pool": target.get("scrapePool", ""),
            "image": discovered.get("__meta_kubernetes_pod_container_image", ""),
            "imageSource": "Prometheus Kubernetes target discovery" if discovered.get("__meta_kubernetes_pod_container_image") else "unknown; exporter may run as a node service",
            "podIP": discovered.get("__meta_kubernetes_pod_ip", ""),
            "address": discovered.get("__address__", ""), "labels": labels}


class Discovery:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.lock = threading.Lock()
        self.refresh_lock = threading.Lock()
        self.query_slots = threading.BoundedSemaphore(4)
        self.catalog = None
        self.providers = {}
        self.cache = {}

    def prom(self, path, params=None):
        url = self.base + "/api/v1/" + path
        if params:
            url += "?" + urllib.parse.urlencode(params, doseq=True)
        with self.query_slots:
            try:
                with urllib.request.urlopen(url, timeout=35) as response:
                    result = json.load(response)
            except urllib.error.HTTPError as exc:
                detail = exc.read(2048).decode("utf-8", "replace")
                raise UpstreamError(f"Prometheus HTTP {exc.code}: {detail}", status=exc.code) from exc
            except (urllib.error.URLError, TimeoutError, ConnectionResetError, RemoteDisconnected) as exc:
                raise UpstreamError(f"Prometheus connection failed: {exc}") from exc
        if result.get("status") != "success":
            raise UpstreamError(result.get("error", "Prometheus returned an unsuccessful response"))
        return result

    def discover(self, force=False):
        with self.refresh_lock:
            if self.catalog and not force and time.time() - self.catalog["discoveredAt"] < 300:
                return self.catalog
            started = time.time()
            with ThreadPoolExecutor(max_workers=3) as pool:
                meta = pool.submit(self.prom, "metadata")
                targets = pool.submit(self.prom, "targets", {"state": "active"})
                inventory = pool.submit(self.prom, "query", {"query": 'count by (__name__,job) ({__name__!=""})', "timeout": "25s"})
                metadata = meta.result()["data"]
                target_warning = []
                try:
                    raw_targets = targets.result()["data"]["activeTargets"]
                except UpstreamError as exc:
                    if exc.status not in (404, 405, 501):
                        raise
                    raw_targets = []
                    target_warning = ["Scrape target API is unavailable on this query endpoint; source details are unknown, while metric-label discovery remains available."]
                inventory_response = inventory.result()
                rows = inventory_response["data"]["result"]
            by_job = defaultdict(dict)
            for row in rows:
                name = row["metric"].get("__name__")
                if name:
                    by_job[row["metric"].get("job", "")][name] = int(float(row["value"][1]))
            smart_attributes = defaultdict(list)
            if any("smartmon_attr_raw_value" in counts for counts in by_job.values()):
                attributes = self.prom("query", {"query": "count by (job,name) (smartmon_attr_raw_value)", "timeout": "20s"})
                for row in attributes["data"]["result"]:
                    if row["metric"].get("name"):
                        smart_attributes[row["metric"].get("job", "")].append((row["metric"]["name"], int(float(row["value"][1]))))
            providers = {}
            all_targets = [target_details(t) for t in raw_targets]
            for job, counts in by_job.items():
                names = set(counts)
                groups = defaultdict(list)
                for name in sorted(names):
                    base = family(name, names, metadata)
                    if base != name:
                        # Histogram components are represented by one chart, not dropped.
                        if name.endswith("_bucket"):
                            groups[base].append(name)
                        continue
                    groups[base].append(name)
                for name, members in groups.items():
                    metric = infer(name, names, metadata)
                    metric["members"] = sorted(n for n in names if family(n, names, metadata) == name)
                    metric["seriesCount"] = counts.get(name, counts.get(name + "_bucket", 0))
                    prefix = next((p for p in sorted(PREFIXES, key=len, reverse=True) if name.startswith(p + "_")), "")
                    # Unknown prefixes inherit the scrape job instead of inventing semantics.
                    category = prefix or "application"
                    key = hashlib.sha256((job + "\0" + category).encode()).hexdigest()[:16]
                    if key not in providers:
                        sources = [t for t in all_targets if t["job"] == job]
                        providers[key] = {"id": key, "name": category if prefix else job or "recording rules / no job",
                                          "prefix": prefix, "job": job, "metrics": [], "sources": sources,
                                          "sourceKinds": sorted({t["kind"] for t in sources}) or ["Unknown"],
                                          "images": sorted({t["image"] for t in sources if t["image"]}),
                                          "subject": "Node" if prefix in ("node", "machine") else "Pod / container" if prefix == "container" else "Metric labels",
                                          "providerBasis": "metric prefix + scrape job" if prefix else "scrape job"}
                    if name == "smartmon_attr_raw_value" and smart_attributes[job]:
                        providers[key]["metrics"].extend(smart_attribute_metric(metric, attribute, count)
                                                       for attribute, count in smart_attributes[job])
                    else:
                        providers[key]["metrics"].append(metric)
            summaries, unsupported = [], []
            for provider in providers.values():
                provider["metrics"].sort(key=lambda m: (m["type"] == "unsupported", m["name"]))
                summary = {k: v for k, v in provider.items() if k not in ("metrics", "sources")}
                summary.update(metricCount=len(provider["metrics"]), sourceCount=len(provider["sources"]),
                               handled=sum(m["type"] != "unsupported" for m in provider["metrics"]))
                summaries.append(summary)
                unsupported.extend({"provider": provider["id"], "providerName": provider["name"], "job": provider["job"], **m} for m in provider["metrics"] if m["type"] == "unsupported")
            catalog = {"discoveredAt": time.time(), "duration": round(time.time() - started, 2),
                       "providers": sorted(summaries, key=lambda p: (-p["metricCount"], p["job"], p["name"])),
                       "targets": len(all_targets), "metricJobPairs": len(rows), "unsupported": unsupported,
                       "warnings": inventory_response.get("warnings", []) + target_warning,
                       "scope": "All metrics visible to this Prometheus. Filters are exploratory, not access control."}
            catalog["searchIndex"] = [
                {"provider": p["id"], "job": p["job"], "family": p["prefix"] or "application",
                 "name": m["name"], "title": m.get("title", m["name"]), "type": m["type"], "unit": m["unit"], "images": p["images"]}
                for p in providers.values() for m in p["metrics"]
            ]
            with self.lock:
                self.providers, self.catalog = providers, catalog
                self.cache.clear()
            return catalog

    def provider(self, key):
        self.discover()
        with self.lock:
            if key not in self.providers:
                raise ValueError("Unknown provider; reload discovery")
            return self.providers[key]

    def labels(self, provider):
        cache_key = ("labels", provider["id"])
        with self.lock:
            cached = self.cache.get(cache_key)
        if cached and time.time() - cached[0] < 300:
            return cached[1]
        # A single bounded series-discovery request supplies useful dimensions,
        # including subject labels that differ from the exporter's own target labels.
        names = [n for m in provider["metrics"] for n in m["members"]]
        pattern = "(?:" + "|".join(re.escape(n) for n in names) + ")"
        match = "{" + f"job={quoted(provider['job'])},__name__=~{quoted(pattern)}" + "}"
        now = int(time.time())
        response = self.prom("series", {"match[]": match, "start": now - 300, "end": now, "limit": 5001})
        series = response["data"]
        values = {label: sorted({x[label] for x in series if x.get(label)}) for label in LABELS}
        result = {"values": values, "sampledSeries": len(series), "limited": len(series) >= 5001,
                  "warnings": response.get("warnings", [])}
        with self.lock:
            self.cache[cache_key] = (time.time(), result)
        return result

    def provider_details(self, provider):
        key = ("sources", provider["id"])
        with self.lock:
            cached = self.cache.get(key)
        if cached and time.time() - cached[0] < 300:
            return cached[1]
        names = [n for m in provider["metrics"] for n in m["members"]]
        pattern = "(?:" + "|".join(re.escape(n) for n in names) + ")"
        match = "{" + f"job={quoted(provider['job'])},__name__=~{quoted(pattern)}" + "}"
        response = self.prom("query", {"query": f"count by (instance,metrics_path) ({match})", "timeout": "20s"})
        observed = [r["metric"] for r in response["data"]["result"]]
        sources = []
        for target in provider["sources"]:
            matches = [r for r in observed if r.get("instance") == target["instance"]
                       and (not r.get("metrics_path") or r["metrics_path"] == target["path"])]
            if matches:
                sources.append({**target, "matchBasis": "instance + metrics_path" if any(r.get("metrics_path") for r in matches)
                                else "instance + job; path attribution unavailable from metric labels"})
        result = {**provider, "sources": sources,
                  "images": sorted({s["image"] for s in sources if s.get("image")}),
                  "sourceKinds": sorted({s["kind"] for s in sources}) or ["Unknown"],
                  "sourceWarnings": response.get("warnings", [])}
        with self.lock:
            self.cache[key] = (time.time(), result)
        return result

    def chart(self, provider, name, filters, seconds):
        metric = next((m for m in provider["metrics"] if m["name"] == name), None)
        if not metric:
            raise ValueError("Metric is not part of this provider")
        if metric["type"] == "unsupported":
            raise ValueError(metric["reason"])
        now = int(time.time() // 15 * 15)
        step = max(15, seconds // 120)
        key = ("chart", provider["id"], name, tuple(sorted(filters.items())), seconds, now)
        with self.lock:
            cached = self.cache.get(key)
        if cached:
            return cached[1]
        base = name + "_bucket" if metric.get("encoding") == "classic" else metric.get("queryMetric", name)
        sel = selector(base, provider["job"], filters)
        if metric.get("fixedLabels"):
            sel = sel[:-1] + "," + ",".join(f"{k}={quoted(v)}" for k, v in metric["fixedLabels"].items()) + "}"
        if metric["type"] == "rate":
            expression = f"topk(12,rate({sel}[5m]))"
        elif metric["type"] == "heatmap":
            expression = f"sum by (le) (rate({sel}[5m]))" if metric["encoding"] == "classic" else f"sum(rate({sel}[5m]))"
        else:
            expression = sel
        if metric.get("normalization"):
            expression = f"({expression}) * {metric['normalization']['factor']}"
        params = {"query": expression, "timeout": "20s", "limit": 201}
        instant = metric["type"] == "info"
        if not instant:
            params.update(start=now - seconds, end=now, step=step)
        response = self.prom("query" if instant else "query_range", params)
        rows = response["data"]["result"]
        warnings = response.get("warnings", []) + response.get("infos", [])
        result = {"metric": metric, "query": expression, "start": now - seconds, "end": now,
                  "step": step, "warnings": warnings, "type": metric["type"], "series": [], "buckets": []}
        if metric["type"] == "heatmap":
            if metric["encoding"] == "classic":
                self.classic_heatmap(rows, result)
            else:
                self.native_heatmap(rows, result)
            result["note"] = "Observation rate by bucket; summed across matching sources. Bucket bands have equal visual height."
        else:
            # Keep a bounded selection, with the limit visible to the viewer.
            result["availableSeries"] = len(rows)
            if len(rows) >= 201:
                warnings.append("Upstream result capped at 201 series; narrow the label filters.")
            result["series"] = rows[:12]
            if len(rows) > 12 or metric["type"] == "rate":
                warnings.append("Showing at most 12 series. Counter queries select top 12 at each evaluation; narrow filters for complete per-entity charts.")
            if metric["type"] == "state":
                numeric = metric.get("state", {}).get("encoding") == "numeric"
                state_label = next((label for label in ("state", "phase", "condition", "status") if any(label in r["metric"] for r in rows)), None)
                if numeric:
                    result["stateEncoding"] = "numeric"
                    result["note"] = metric["state"]["note"]
                    known = {float(value) for value in metric["state"]["values"]}
                    unknown = sorted({float(v) for r in rows for _, v in r.get("values", []) if math.isfinite(float(v)) and float(v) not in known})
                    if unknown:
                        warnings.append("Unrecognized numeric state codes rendered as Unknown: " + ", ".join(str(v) for v in unknown))
                elif not state_label:
                    result.update(type="unsupported", reason="State-like name has no state/phase/condition/status label; numeric values need explicit decoding")
                elif any(float(v) not in (0, 1) for r in rows for _, v in r.get("values", []) if math.isfinite(float(v))):
                    result.update(type="unsupported", reason="State-like metric is not one-hot (0/1); needs an explicit decoding recipe")
                else:
                    result["stateLabel"] = state_label
                    result["note"] = "Raw labeled 0/1 state bands; multiple active states are retained rather than inventing a single enum."
        with self.lock:
            if len(self.cache) > 500:
                self.cache = {k: v for k, v in self.cache.items() if time.time() - v[0] < 30}
            self.cache[key] = (time.time(), result)
        return result

    def info_rows(self, job, name, scope=None):
        scope = scope or {}
        key = ("info", job, name, tuple(sorted(scope.items())), int(time.time() // 15))
        with self.lock:
            cached = self.cache.get(key)
        if cached:
            return cached[1]
        sel = selector(name, job, scope)
        # A metadata metric must be active (value 1) and recently scraped.
        response = self.prom("query", {"query": f"({sel} == 1) and (timestamp({sel}) > time() - 300)",
                                      "timeout": "15s", "limit": 1001})
        rows = response["data"]["result"]
        # Partial store responses cannot certify that metadata is unique.
        result = (rows, len(rows) >= 1001 or bool(response.get("warnings")), response.get("warnings", []))
        with self.lock:
            self.cache[key] = (time.time(), result)
        return result

    def joins(self, provider, name, filters, seconds):
        chart = self.chart(provider, name, filters, seconds)
        with self.lock:
            names = {m["name"] for p in self.providers.values() if p["job"] == provider["job"]
                     for m in p["metrics"] if m["type"] == "info" and m["name"].endswith("_info") and m["name"] != name}
        # Prefix similarity ranks bounded candidates; label cardinality decides eligibility.
        prefix = name.split("_")[0] + "_"
        candidates = sorted(names, key=lambda n: (not n.startswith(prefix), n))[:JOIN_CANDIDATE_LIMIT]
        scope = {k: filters[k] for k in JOIN_SCOPE_LABELS if filters.get(k)}
        plans = []
        with ThreadPoolExecutor(max_workers=4) as pool:
            futures = [(n, pool.submit(self.info_rows, provider["job"], n, scope)) for n in candidates]
            for info_name, future in futures:
                rows, limited, warnings = future.result()
                plan = info_join_plan(chart["series"], rows, info_name, limited)
                plan["warnings"] = warnings
                plans.append(plan)
        return {"candidates": sorted(plans, key=lambda p: (not p["eligible"], -p["coverage"], -len(p["addedLabels"]))),
                "scope": "Same scrape job with exact cluster/region keys when present; current metadata for displayed chart entities, not historical ownership",
                "candidateLimit": JOIN_CANDIDATE_LIMIT, "availableCandidates": len(names)}

    def enriched_chart(self, provider, name, filters, seconds, info_name):
        chart = self.chart(provider, name, filters, seconds)
        plans = self.joins(provider, name, filters, seconds)
        plan = next((p for p in plans["candidates"] if p["metric"] == info_name), None)
        if not plan:
            raise ValueError("Info metric is not a suggested candidate for this chart")
        scope = {k: filters[k] for k in JOIN_SCOPE_LABELS if filters.get(k)}
        rows, limited, _ = self.info_rows(provider["job"], info_name, scope)
        # Validate against this exact metadata snapshot before every attachment.
        plan = info_join_plan(chart["series"], rows, info_name, limited)
        result = {**chart, "enrichment": {**plan, "scope": plans["scope"], "evaluatedAt": time.time()}}
        if plan["eligible"]:
            result["series"] = enrich_info_rows(chart["series"], rows, plan)
        else:
            result["warnings"] = [*chart["warnings"], "Info enrichment disabled: " + plan["reason"]]
        return result

    @staticmethod
    def classic_heatmap(rows, result):
        buckets = sorted(rows, key=lambda r: float(r["metric"]["le"]))
        previous = {}
        for row in buckets:
            current = {t: float(v) for t, v in row.get("values", [])}
            values = []
            for t, value in current.items():
                delta = value - previous.get(t, math.nan) if previous else value
                if math.isfinite(delta) and delta < -1e-6:
                    raise ValueError("Nonmonotonic classic buckets; sources may use incompatible bucket layouts. Narrow instance filters.")
                values.append([t, max(0, delta) if math.isfinite(delta) else None])
            label = "≤ " + row["metric"]["le"] if not previous else last_bound + " … " + row["metric"]["le"]
            result["buckets"].append({"label": label, "values": values})
            previous = current
            last_bound = row["metric"]["le"]

    @staticmethod
    def native_heatmap(rows, result):
        buckets = defaultdict(list)
        for row in rows:
            for timestamp, histogram in row.get("histograms", []):
                for _, lo, hi, count in histogram.get("buckets", []):
                    buckets[(lo, hi)].append([timestamp, float(count)])
        if rows and not buckets:
            raise ValueError("Histogram metadata is present but no native histogram samples were returned; a custom recipe is needed")
        if len(buckets) > 160:
            raise ValueError("Native histogram has more than 160 bucket intervals; needs an explicit coarser-bucket recipe")
        result["buckets"] = [{"label": f"{lo} … {hi}", "values": values} for (lo, hi), values in sorted(buckets.items(), key=lambda x: float(x[0][0]))]


class Handler(BaseHTTPRequestHandler):
    discovery = None
    auth = None
    auth_error = ()

    def send(self, status, data, content_type="application/json", headers=()):
        payload = json.dumps(data, allow_nan=False).encode() if content_type == "application/json" else data
        self.send_response(status)
        self.send_header("Content-Type", content_type + "; charset=utf-8")
        self.send_header("Content-Length", str(len(payload)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
        for name, value in headers:
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(payload)

    def redirect(self, location, cookies=()):
        self.send(302, b"", "text/plain", [("Location", location), *(("Set-Cookie", cookie) for cookie in cookies)])

    def handle_auth(self, path, params):
        if path == "/auth/signed-out":
            self.send(200, b'<!doctype html><title>Signed out</title><h1>Signed out of Anafarg</h1><p><a href="/auth/login">Sign in again</a></p>', "text/html")
            return True
        if path == "/api/session":
            session = self.auth.session(self.headers.get("Cookie")) if self.auth else None
            self.send(200, {"mode": "oidc" if self.auth else "anonymous",
                            "user": {"name": session["name"], "sub": session["sub"]} if session else None,
                            "csrf": session["csrf"] if session else None})
            return True
        if not self.auth or path == "/healthz":
            return False
        try:
            if path == "/auth/login":
                location, cookie = self.auth.begin(params.get("next", "/"))
                self.redirect(location, [cookie])
                return True
            if path == "/auth/callback":
                location, cookie = self.auth.complete(params, self.headers.get("Cookie"))
                self.redirect(location, [cookie, self.auth.cookie("__Host-anafarg-login", "", 0)])
                return True
        except self.auth_error:
            LOG.warning("OIDC login failed on %s", path)
            self.send(401, {"error": "Sign-in failed or expired; please try again", "login": "/auth/login"},
                      headers=[("Set-Cookie", self.auth.cookie("__Host-anafarg-login", "", 0))])
            return True
        if self.auth.session(self.headers.get("Cookie")):
            return False
        login = "/auth/login?" + urllib.parse.urlencode({"next": self.path})
        if path.startswith("/api/"):
            self.send(401, {"error": "Sign-in required", "login": login})
        else:
            self.redirect(login)
        return True

    def do_GET(self):
        parsed = urllib.parse.urlsplit(self.path)
        params = dict(urllib.parse.parse_qsl(parsed.query))
        try:
            if parsed.path == "/favicon.ico":
                self.send(204, b"", "image/x-icon")
                return
            if self.handle_auth(parsed.path, params):
                return
            if parsed.path in ("/", "/index.html"):
                self.send(200, Path(__file__).with_name("index.html").read_bytes(), "text/html")
            elif parsed.path == "/healthz":
                self.send(200, {"status": "ok"})
            elif parsed.path == "/api/catalog":
                self.send(200, self.discovery.discover(params.get("refresh") == "1"))
            elif parsed.path in ("/api/provider", "/api/labels", "/api/chart", "/api/joins"):
                provider = self.discovery.provider(params.get("id", ""))
                if parsed.path == "/api/provider":
                    self.send(200, self.discovery.provider_details(provider))
                elif parsed.path == "/api/labels":
                    self.send(200, self.discovery.labels(provider))
                else:
                    seconds = int(params.get("range", "3600"))
                    if seconds not in (900, 3600, 21600):
                        raise ValueError("Unsupported time range")
                    filters = {k: params[k] for k in LABELS if params.get(k)}
                    if parsed.path == "/api/joins":
                        result = self.discovery.joins(provider, params.get("metric", ""), filters, seconds)
                    elif params.get("info"):
                        result = self.discovery.enriched_chart(provider, params.get("metric", ""), filters, seconds, params["info"])
                    else:
                        result = self.discovery.chart(provider, params.get("metric", ""), filters, seconds)
                    self.send(200, result)
            else:
                self.send(404, {"error": "Not found"})
        except ValueError as exc:
            self.send(400, {"error": str(exc)})
        except UpstreamError as exc:
            self.send(502, {"error": str(exc)})
        except (BrokenPipeError, ConnectionResetError):
            pass

    def do_POST(self):
        if urllib.parse.urlsplit(self.path).path != "/auth/logout" or not self.auth:
            self.send(404, {"error": "Not found"})
            return
        session = self.auth.session(self.headers.get("Cookie"))
        if not self.auth.logout_allowed(session, self.headers.get("X-CSRF-Token"), self.headers.get("Origin")):
            self.send(403, {"error": "Invalid logout request"})
            return
        self.send(200, {"loggedOut": True}, headers=[("Set-Cookie", self.auth.cookie("__Host-anafarg-session", "", 0))])

    def log_message(self, fmt, *args):
        # Callback queries contain authorization codes and must not reach logs.
        LOG.info("%s %s", self.command, urllib.parse.urlsplit(self.path).path)


class DualStackHTTPServer(ThreadingHTTPServer):
    address_family = socket.AF_INET6

    def server_bind(self):
        self.socket.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        super().server_bind()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--prometheus", default=os.environ.get("PROMETHEUS_URL", "http://prometheus-operated.monitoring.svc:9090"))
    parser.add_argument("--host", default=os.environ.get("HOST", "127.0.0.1"))
    parser.add_argument("--port", type=int, default=int(os.environ.get("PORT", "8787")))
    parser.add_argument("--auth-mode", choices=("oidc", "anonymous"), default=os.environ.get("AUTH_MODE", "oidc"))
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s")
    Handler.discovery = Discovery(args.prometheus)
    if args.auth_mode == "oidc":
        from oidc import AuthFailure, OIDC
        Handler.auth, Handler.auth_error = OIDC.from_environment(), AuthFailure
    else:
        Handler.auth = None
    server_type = DualStackHTTPServer if ":" in args.host else ThreadingHTTPServer
    server = server_type((args.host, args.port), Handler)
    server.daemon_threads = True
    LOG.info("Anafarg: http://%s:%s (Prometheus %s); authentication=%s", args.host, args.port, args.prometheus, args.auth_mode)
    signal.signal(signal.SIGTERM, lambda *_: threading.Thread(target=server.shutdown, daemon=True).start())
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        LOG.info("Stopping")
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
