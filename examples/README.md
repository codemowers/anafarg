# Anafarg custom resource examples

Proposed resources from [the design](../DESIGN.md); no CRDs or controller exist yet. Metric definitions and visualization recipes come from discovery, so three kinds remain:

| Kind | Responsibility | Typical owner |
| --- | --- | --- |
| `DataSource` | Prometheus endpoint and CR identity, relabel rules, query limits, public query identity. Discovery runs per DataSource. | Platform operator |
| `Chart` | How discovered families are rendered: selection, matchers, aggregation, top-N, derived values, info joins, view and legend. No layout or access policy. | Application or platform owner |
| `Dashboard` | Stacks charts into a layout; time defaults, label variables, viewer policy. | Application owner |

A dashboard leaf either references a `Chart` (`chartRef`) or embeds the same schema inline (`chart:`). Inline charts inherit the dashboard's `dataSourceRef`. Use a `Chart` resource when a chart is reused, needs its own URL, or is complex enough to review separately.

| File | Shows |
| --- | --- |
| [01-datasource.yaml](01-datasource.yaml) | Platform source with relabel rules; tenant source with a public query identity |
| [02-node-dashboard.yaml](02-node-dashboard.yaml) | Inline discovered charts: rate/line/info, rows, SMART attribute with pinned info join, catalog expansion |
| [03-workload-dashboards.yaml](03-workload-dashboards.yaml) | Tenant dashboard with variables, numeric and one-hot states, histogram heatmap; public status page |
| [04-rbac.yaml](04-rbac.yaml) | View grants, Prometheus CR query grant, public identity, publish verb |
| [05-overview-charts.yaml](05-overview-charts.yaml) | 18 `Chart` resources porting `kube/grafana/files/dashboards/overview.json` |
| [06-overview-dashboard.yaml](06-overview-dashboard.yaml) | The overview layout, referencing those charts |

## Discovered families

The discovery spike (`spike/server.py`) groups metric families by scrape job and decides one chart type per family:

| Discovered type | Default rendering | Source |
| --- | --- | --- |
| `rate` | Per-second rate line; `_seconds_total` shows utilization % | Counter metadata, `_total`, summary `_count` |
| `line` | Sampled value line; timestamps show age | Gauge metadata, unit suffixes, SMART attributes |
| `heatmap` | Bucket observation rates over time | Classic `_bucket` family or native histogram |
| `state` | Timeline of named states | Documented numeric codes or one-hot `state`/`phase` labels |
| `info` | Metadata table | `_info`, `_labels`, `_annotations` |

Exporter knowledge, such as SMART attribute splitting and NVMe byte normalization, belongs to discovery; charts never restate it. A chart names a family as `metric: {job, name}` exactly as the catalog lists it. `type` is an optional assertion that turns discovery drift into a visible chart error.

## Chart schema

A chart's source is exactly one of:

| Source | Use |
| --- | --- |
| `metric: {job, name, type}` | One discovered family |
| `series: [{job, name, legend, match?, where?}]` | Overlay of families with the same unit (read/write, temperature sources) |
| `combine: {op: difference \| ratio \| sum, of: [a, b]}` | Derived value from two families of the same job and type. Labels must match one-to-one after aggregation; this is checked at runtime. `ratio` yields a fraction; `denominator: positive` drops zero denominators. |
| `alerts: {severityOrder, exclude, top}` | Built-in firing-alerts timeline. `ALERTS` has no stable job, so discovery cannot own it. |

Refinements, each replacing a PromQL idiom with typed data:

| Field | Replaces | Validation |
| --- | --- | --- |
| `match`: `value` or `{ne, re, nre, in, notIn}` | `container!=""`, `mode!~"idle\|iowait"` | Label must exist in the discovered series; values are escaped |
| `aggregate: {op, by \| without}`, optional `then` | `sum by`, `max without (instance, pod)` | Counters are rated before aggregation; gauges need an explicit op |
| `top: {n, at: end}` | `topk(5, … @ end())` | Fixed series set over the range, unlike per-step `topk` |
| `where: {info, match?, keys?, job?}` | `and on (…) node_disk_info{rotational="1"}` | Same uniqueness and scope validation as `enrich` |
| `enrich: {info, keys?, labels?, job?}` | `* on (…) group_left (model, serial) …_info` | Left join; an invalid join is dropped with a warning and the chart still renders |
| `view: cumulative \| latest` | Raw counter (TBW), table panels | `cumulative` only for counters |
| `stack`, `legend`, `columns`, `title` | Grafana stacking, `legendFormat`, organize transforms | `stack` only for additive (`sum`) results |

Without `aggregate` and `top`, a chart keeps discovery's defaults: per-series rates and the top 12 series. `where`/`enrich` with `job` set join across scrape jobs, for example node-exporter with `kube_node_info`; keys must then include the scope labels and an entity label. The spike only joins within one job.

## Relabeling

Fix labels at scrape time (ServiceMonitor relabelings) when you can. Third-party charts, shared Prometheus instances, or textfile collectors sometimes make that impossible. A DataSource `relabel` rule then derives a label at query time:

```yaml
relabel:
- job: monitoring/node-exporter
  metrics: ["node_disk_*"]       # optional; default all families of the job
  targetLabel: controller
  sourceLabel: device
  regex: "(nvme[0-9]+)n[0-9]+"   # anchored; non-matching series are unchanged
```

Each rule compiles to `label_replace` around the selector, before rate and aggregation. `onlyIfMissing: true` compiles to `label_replace(sel{node=""}, …) or sel{node!=""}`. Rules belong to the DataSource because they describe the data, not one chart: discovery, label variables, joins and every chart see the derived labels. Rules may not write `namespace`, `cluster`, `region`, `job` or `instance`, so relabeling can never change which monitor grant authorizes a series. Charts cannot relabel.

## Stacking

`layout.stack` places items vertically. An item is one of:

- `chartRef` or inline `chart`: one chart.
- `row`: children laid out by `weight` and `minWidth`, wrapping as described in the design's layout contract. Grafana grid widths translate directly: 12+12 is 1:1, 16+8 is 2:1.
- `catalog`: expands to every discovered family in a job that matches `include` globs and `types`, with default rendering, sorted by name and capped by `limit`. This is the declarative form of the explorer's "show all provider metrics". Unsupported families go to a "not shown" list rather than being dropped silently.

Items take an optional `id` (for panel URLs and image export) and `height`.

Dashboard `variables` bind a label for every chart whose series carry it before aggregation; values come from label discovery. Charts without the label show that they are unfiltered by it. A chart that pins the same label with `match` fails validation. Variables only add matchers; they never remove the job matchers that authorize a selector.

## Scope and access

Metric access comes from the viewer, not the DataSource. Anafarg parses every compiled expression and requires each selector to name its `job`. The viewer must have `get` on the PodMonitor, ServiceMonitor, Probe or ScrapeConfig that scrapes that job; the mapping comes from Prometheus Operator's scrape pool names (`podMonitor/<namespace>/<name>/…`). Because authorization applies to every leaf selector, aggregation, joins, `combine` and `label_replace` cannot widen scope. Panels the viewer can't read show a permission notice; the rest of the dashboard renders.

[04-rbac.yaml](04-rbac.yaml) adds monitors to the aggregated `view` role, so a namespace viewer reads that namespace's metrics. The node-exporter, kubelet and kube-state-metrics monitors are bound to `system:authenticated`, readable by every signed-in user. The cluster's admission policies, not Anafarg, guarantee that monitors and rules cannot forge `job`, `instance` or `namespace`.

Viewing also requires `get` on the dashboard or chart. Dashboard `get` covers its referenced charts' panels; it does not grant the standalone chart routes. Public dashboards use the DataSource's `queryServiceAccountRef`, whose monitor grants decide what is published, and need a separate `publish` grant. URLs:

- `/monitoring/dashboard/overview`
- `/monitoring/chart/nvme-throughput`
- `/shop/dashboard/shop-status/panel/latency/render.png`

Job and metric names are illustrative where they depend on the target exporters (`shop/api`, `shop_*`, `agent-operator`, `topolvm-node`, `minio`). `monitoring/node-exporter` (PodMonitor default job), `kubelet` and `kube-state-metrics` match the monitors on ee-lte-1.
