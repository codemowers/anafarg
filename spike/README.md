# Prometheus metric discovery spike

Python discovery server and a dependency-free browser UI, now also packaged with optional Passmower OIDC login. The laptop demo explicitly uses anonymous mode and a Prometheus port-forward; the container/Kubernetes deployment defaults to OIDC. See [the package instructions](../README.md).

```sh
kubectl --context ee-lte-1.codemowers.io -n monitoring port-forward svc/prometheus-operated 19090:9090 --address 127.0.0.1
```

In a second terminal, from the repository root:

```sh
python3 spike/server.py --auth-mode anonymous --prometheus http://127.0.0.1:19090
```

Open <http://127.0.0.1:8787>. Both listeners bind to loopback. Use `--prometheus`, `--host`, and `--port` to change endpoints. Keep the port-forward running; a lost forward produces visible upstream errors.

The current laptop session runs both processes as transient systemd user services with automatic restarts. They survive tool-session exits but are not installed for startup after reboot. Inspect, restart, or stop them with:

```sh
systemctl --user status anafarg-spike anafarg-prometheus-forward
systemctl --user restart anafarg-spike anafarg-prometheus-forward
systemctl --user stop anafarg-spike anafarg-prometheus-forward
```

Stop these services before starting the foreground commands above on the same ports.

## Discovery behavior

- Enumerates current metric names and jobs through an instant `count by (__name__,job)` query. Metadata supplies types, descriptions, and units; naming conventions provide fallbacks. Discovery is cached for five minutes and can be refreshed manually.
- Groups known prefixes such as `node_`, `container_`, `kube_`, and `go_` within their scrape jobs. Other names inherit the job. A provider page automatically builds chart candidates without YAML.
- Counter metadata or `_total` becomes a rate over five minutes. Gauges become lines. Classic histogram components become one heatmap of interval observation rates. Native histogram metadata selects native bucket decoding. Exporter summary quantiles remain separate lines. Information metrics become label tables.
- State-like names are candidates for labeled 0/1 bands. Values without state labels or numeric enums without decoding are reported as unsupported. Bands preserve the raw series; the spike does not invent enum meanings or merge independent states.
- Documented numeric enums have explicit exporter-specific decoders. cAdvisor's `container_health_state` renders `-1` as **No health check**, `0` as **Starting / unhealthy**, and `1` as **Healthy**, with stable state colors. Unrecognized codes remain visibly unknown. This is cAdvisor's container health-check result, separate from Kubernetes readiness probes. [cAdvisor decoder](https://github.com/google/cadvisor/blob/master/lib/metrics/prometheus.go#L2429)
- Reads scrape targets for exporter identity, IPv4/IPv6 host, port, scheme, path, health, and interval. Provider source attribution matches observed instance and `metrics_path` where available. If metric labels lack path attribution, the UI retains the ambiguity instead of claiming a proven path.
- Identifies exporter container images from Kubernetes scrape-discovery metadata. Provider headers list images, source rows show the image and evidence, and global search matches image names. A workload's `image` metric label is not treated as the exporter image. Node services and targets without discovery metadata remain unknown.
- Distinguishes a Node source such as kubelet/node-exporter from a Pod exporter. A node-exporter Pod still describes a Node. Container metric subjects are Pods/containers even though kubelet is the scraped Node source.
- Discovers node, instance, namespace, pod, and container filter values from metric series. The namespace filter describes the metric's label, which can differ from the exporter namespace.
- Hides labels shared by every displayed series and filters with only one choice. Prefers node names to instance addresses, including unambiguous node identities recovered from scrape targets. Node-exporter views omit exporter namespace, Pod, container, and scrape plumbing. Container views omit runtime/cgroup IDs when a named Pod and container already identify the subject. Distinct series stay separate, with numbered legends if their simplified labels coincide. Full original labels remain in hover text and the chart's collapsed diagnostic details; these heuristics do not change queries or aggregate data.
- Shares unit formatting across heatmap boundaries and tooltips, numeric axes, information values, and legends. Bytes use binary prefixes, durations scale from nanoseconds to days, ratios display percentages, counts use compact magnitudes, and rates include `/s`. Heatmap colors remain observation rates even when their bucket boundaries measure bytes or time. Unknown declared units remain visible beside compact numbers.
- Splits `smartmon_attr_raw_value` by its `name` label before querying or applying the series limit. Temperature, power-on time, sector counts, cycles, and common error counts get separate named charts and units. Values remain sampled raw levels, without automatic rates or failure thresholds. Ambiguous raw encodings such as read/seek error fields and spin-up time stay in the unsupported list. The collector exposes raw values as gauges; their interpretation can be vendor-specific. [Collector implementation](https://github.com/prometheus-community/node-exporter-textfile-collector-scripts/blob/master/smartmon.py)
- Counter-rate charts ending in `_seconds_total` display time utilization as a percentage: 0.5 seconds/second becomes 50%. Values above 100% remain valid for parallel work or multiple CPUs; series and aggregation are unchanged.
- NVMe `nvme_data_units_written_total` and `nvme_data_units_read_total` convert the reported thousands of 512-byte units to bytes using a factor of 512,000. Their default rate charts therefore display humanized bytes/second. Conversion preserves the device counter's reporting granularity; it does not infer exact individual write sizes.
- Gauge charts ending in `_time_seconds` display relative time, with the exact ISO/local timestamp on hover. Counter rates and histogram durations are excluded from this naming heuristic.
- Durations and relative ages use at most two adjacent units, such as `1m 30s`, `2h 15m`, `3d 4h`, and `2y 320d`. Elapsed years use 365 days; the second displayed unit is rounded, with carry into the larger unit at boundaries. Subsecond durations use seconds/milliseconds, milliseconds/microseconds, or microseconds/nanoseconds.
- Lists unsupported metadata/naming cases globally and per provider. Evaluation errors and incompatible state/histogram samples appear in the provider's unhandled list as charts are evaluated.

## Try metadata joins

Refresh the UI, open a chart, and expand **Enrich with info**. Select **Find compatible info metrics**, then choose an enabled **Use** button. The candidate list shows inferred keys, added labels, coverage of displayed entities, and rejected/ambiguous relationships. Applied metadata appears in a table below the controls and in series tooltips. **No enrichment** restores the plain chart.

Two live examples:

- In `monitoring/node-exporter`, search `temperature_celsius` and use `smartmon_device_info` to add disk model, serial, and firmware to the SMART temperature chart.
- In `node`, search `node_cpu_seconds_total` and use `node_uname_info` to add architecture and kernel information to CPU series.

Candidate discovery searches up to 32 `_info` metrics in the same scrape job, using fresh value-1 samples. Keys include common exporter and entity labels; one-to-many conflicting metadata, finer-grained entities, missing scope, partial responses, and capped results are rejected. Exact metadata duplicates can collapse; chart values and identities are never merged, multiplied, or overwritten. Unmatched series remain present. Coverage applies to the displayed series subset, not every series in Prometheus.

`cluster` and `region` are discoverable filters and mandatory join-key components whenever present. Queries and caches preserve the selected external-label scope. This supports the identity model of a Thanos query layer without guessing scope from IP addresses. Known replica labels are excluded from descriptive payloads, but disagreeing replica metadata remains ambiguous. Numeric-series deduplication belongs to the query endpoint. If an aggregate endpoint lacks the scrape-target API, metrics remain discoverable while target addresses are reported as unknown. These behaviors have synthetic multicluster tests; the current live instance is reached directly through Prometheus, not a Thanos deployment.

Enrichment is explicitly **current metadata**. It does not claim a disk or Pod had the same metadata throughout the chart's historical window. Cross-job joins, label aliases, persistent selections, and historical enrichment are outside this experiment.

## Bounds and limitations

This is an exploration spike, not the namespace-isolated, RBAC-protected implementation described in `DESIGN.md`. Authenticated users (or anonymous users when explicitly configured) can view the configured Prometheus data. Filters are not security boundaries. The laptop demo needs no deployment; packaging and a monitoring-namespace deployment are available separately.

The UI starts with 24 chart cards and offers more on demand. Only visible cards fetch data; requests are bounded to four concurrent upstream operations. Visible charts update every 15 seconds without reloading the page. Range queries use about 120 evaluation steps. Numeric charts show at most 12 series; counter queries select top 12 at each evaluation, and the final bounded subset is disclosed. Label discovery samples at most 5,001 series. Limits and upstream errors are visible.

Histogram heatmaps sum matching sources, subtract adjacent classic cumulative buckets, retain overflow, and use equal-height bands labeled with their actual boundaries. Classic sources must share bucket layouts; nonmonotonic merged buckets are rejected, but the spike cannot detect every incompatible source layout. Narrow the instance filter if necessary. Native bucket grids are shown directly with a 160-interval cap; no approximate rebinning is implemented.

Global metadata can conflict across exporters; those metrics are deliberately listed as unsupported rather than arbitrarily choosing a type. Missing metadata, ambiguous states, recording rules without recognized conventions, scrape failures, and expired series may need an explicit recipe. Only currently discoverable series are listed. Image/video export, a dashboard CRD controller, and persistent dashboard storage remain outside this spike.

## Checks

```sh
.venv/bin/python -m unittest discover -s spike -p 'test_*.py' -v
node spike/test_search.mjs
node spike/test_labels.mjs
node spike/test_units.mjs
python3 spike/check_live.py
```

Live verification additionally exercises the catalog, provider attribution, filters, counters, gauges, histograms, states, and information views against the forwarded Prometheus instance. Browser checks cover automatic chart loading, label filtering, and rendering errors.
