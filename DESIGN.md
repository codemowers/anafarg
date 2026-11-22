# Anafarg declarative metrics dashboard design

Status: proposed design. Anafarg is a focused Grafana replacement for Prometheus metrics, configured through Kubernetes resources and YAML. It provides standard visualizations for counters, gauges, histograms, and discrete states, a continuously animated browser UI, and server-rendered output for old browsers and media players.

The central abstraction is **metric definition → visualization recipe → bound chart → dashboard**. Most dashboards should require choosing metrics and labels, rather than writing PromQL or arranging a pixel grid.

## Scope and principles

- YAML is the source of truth. Kubernetes API validation, reconciliation, RBAC, and GitOps provide configuration management. Viewing requires resource read permission; querying requires a separate grant on the backing Prometheus instance.
- Standard metric semantics determine sensible defaults. Overrides cover units, aggregation, grouping, thresholds, and a small set of visual options.
- Dashboards stack vertically by default. Horizontal rows distribute width by weight and wrap automatically.
- Live dashboards update in place. Scrolling time, hover interactions, and layout transitions stay smooth without page reloads.
- A chart and a complete dashboard can each produce an image or video stream without a browser on the viewing device.
- OIDC protects the installation by default. Individual dashboards can explicitly allow public viewing; an installation can instead operate anonymously.

Initial scope excludes alert management, logs, traces, arbitrary plugins, executable dashboard scripts, drag-and-drop authoring, arbitrary CSS, and Grafana JSON compatibility. Prometheus remains responsible for collection, storage, recording rules, and alerting. Existing complex expressions can be exposed through recording rules rather than expanding the dashboard language indefinitely.

## Resource model

Use namespaced resources under the proposed API group `dashboards.anafarg.io/v1alpha1`. Names below are proposed API contracts, not installed CRDs.

| Kind | Responsibility | Typical owner |
| --- | --- | --- |
| `DataSource` | Backing Prometheus CR identity, trusted endpoint/credentials, scrape interval hint, additional label scope, query budgets | Platform operator |
| `MetricDefinition` | Metric names, semantic type, base unit, dimensions, legal aggregations, state decoding | Instrumentation owner |
| `Visualization` | Reusable recipe selecting a renderer and semantic transform | Platform or application owner |
| `Chart` | Bind a metric and recipe to a data source, matchers, grouping, and presentation | Application owner |
| `Dashboard` | Compose charts into a layout, declare variables, time defaults, and viewer policy | Application owner |

Chart, metric, recipe, and dashboard references resolve within the object's namespace. Secret references are also namespace-local. A privileged `DataSource` may reference a Prometheus CR in another namespace, allowing one central Prometheus instance to serve multiple application namespaces; this never changes the metric namespace scope. Shared libraries are versioned YAML bundles copied into application namespaces with Kustomize or Helm. A data source must be defined in that namespace with the credentials and scope intended for its users. Its `prometheus.resourceRef` identifies the real `monitoring.coreos.com/v1` `Prometheus` resource used for the separate `query` authorization check. Arbitrary endpoint-only data sources are outside the initial authorization contract.

Ship a small recipe library: `counter-rate`, `gauge-line`, `gauge-value`, `histogram-heatmap`, `histogram-quantiles`, and `state-timeline`. These are ordinary `Visualization` objects with a constrained renderer/transform schema, not executable extensions. A renderer declares the metric types it accepts; incompatible bindings fail validation.

Keep the common case short: a `Chart` may omit `visualizationRef` and select the standard recipe for its metric type. A dashboard may include an inline chart binding using the same schema as `Chart.spec`, or reference a reusable `Chart`. References and inline definitions are mutually exclusive.

## Example configuration

Complete custom resource examples are in [examples](examples/README.md): data source, six metric definitions, six visualization recipes, eight chart bindings, public and authenticated dashboards, and Kubernetes RBAC grants for viewing and querying. These illustrate the proposed API; CRD schemas and a controller are not implemented yet.

The following example defines request latency once, describes its standard heatmap, binds it to an API service, and composes it with a request-rate chart. The API domain and endpoint are illustrative.

```yaml
apiVersion: dashboards.anafarg.io/v1alpha1
kind: DataSource
metadata:
  name: production
  namespace: observability
spec:
  prometheus:
    resourceRef:
      name: platform
      namespace: monitoring
    url: https://prometheus.example.internal
    authorization:
      bearerTokenSecretRef:
        name: prometheus-reader
        key: token
  scrapeInterval: 15s
  publication:
    allowPublic: true
    queryServiceAccountRef:
      name: dashboard-public
  requiredMatchers:
    - label: cluster
      op: eq
      value: production
  limits:
    maxSeries: 200
    maxRange: 7d
    timeout: 10s
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: MetricDefinition
metadata:
  name: request-duration
  namespace: observability
spec:
  type: histogram
  unit: seconds
  histogram:
    encoding: classic
    bucketMetric: http_request_duration_seconds_bucket
    sumMetric: http_request_duration_seconds_sum
    countMetric: http_request_duration_seconds_count
  dimensions:
    - service
    - method
    - instance
  aggregation:
    allowed: [sum]
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: Visualization
metadata:
  name: latency-heatmap
  namespace: observability
spec:
  accepts: [histogram]
  transform:
    kind: histogramRate
    window: auto
  renderer:
    kind: heatmap
    yScale: log
    colorScale: sqrt
    bucketValue: observationsPerSecond
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: Chart
metadata:
  name: api-latency
  namespace: observability
spec:
  title: API request latency
  metricRef: request-duration
  visualizationRef: latency-heatmap
  dataSourceRef: production
  matchers:
    - label: service
      op: eq
      value: api
  aggregate: sum
  groupBy: []
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: MetricDefinition
metadata:
  name: requests
  namespace: observability
spec:
  type: counter
  metric: http_requests_total
  unit: requests
  dimensions: [service, method, instance]
  aggregation:
    allowed: [sum]
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: Chart
metadata:
  name: api-rate
  namespace: observability
spec:
  title: API requests per second
  metricRef: requests
  visualizationRef: counter-rate
  dataSourceRef: production
  matchers:
    - label: service
      op: eq
      value: api
  aggregate: sum
  groupBy: [method]
---
apiVersion: dashboards.anafarg.io/v1alpha1
kind: Dashboard
metadata:
  name: api-overview
  namespace: observability
spec:
  title: API overview
  access:
    mode: public
  time:
    range: 1h
    updateInterval: 5s
  layout:
    stack:
      - chartRef: api-latency
        height: 320
      - row:
          gap: 16
          children:
            - chartRef: api-rate
              weight: 2
              minWidth: 480
            - chart:
                title: Total API request rate
                metricRef: requests
                dataSourceRef: production
                matchers:
                  - label: service
                    op: eq
                    value: api
                aggregate: sum
                groupBy: []
              weight: 1
              minWidth: 280
```

`counter-rate` in this example comes from the shipped recipe bundle. Schema defaults include a 280-pixel chart height, 320-pixel minimum width, 16-pixel gap, and weight 1. Explicit empty `groupBy: []` means aggregate to one series; an omitted `groupBy` uses the metric definition's declared default, which is empty unless configured.

Units describe source values. A counter measured in requests becomes requests/second under the rate recipe. Display prefixes such as milliseconds are formatting choices; queries and thresholds keep canonical units.

## Metric semantics and query compilation

The backend compiles a typed query plan from the resource graph. Matchers are structured data with `eq`, `neq`, `re`, and `nre` operators; values are serialized with proper PromQL escaping. Metric names, label names, grouping, and transforms are validated before compilation. Initial releases do not accept arbitrary PromQL from viewers.

| Metric type | Default visualization | Query and interpretation |
| --- | --- | --- |
| Counter | Rate line | Apply `rate` to each series before aggregation; account for resets |
| Gauge | Line with latest value | Preserve sampled values; aggregate only using an explicitly allowed operation |
| Histogram | Heatmap | Rate of observations in each bucket over time |
| Enum or state | Discrete timeline with current state | Decode numeric samples or a set of one-hot series into named states |

Counter aggregation must be `sum by (...) (rate(metric{...}[window]))`, rather than rating an already aggregated counter. Gauge definitions may allow `avg`, `min`, `max`, or `sum` as appropriate; the application does not assume that summing temperatures or averaging queue lengths is meaningful. Prometheus documents the reset handling and ordering requirements for `rate`. [Prometheus query functions](https://prometheus.io/docs/prometheus/latest/querying/functions/)

### Standard presentation choices

The recipe catalog separates the metric's mathematical type, its units, and its semantic meaning. The following are proposed presentation choices; the spike currently implements the default visualizations and selected exporter heuristics rather than a complete recipe selector.

| Metric type or semantic kind | Default | Useful alternatives |
| --- | --- | --- |
| Counter | Rate line in units/second | Increase over the selected interval, cumulative counter value, min/max/mean of the derived rate |
| Gauge | Current value and line | Sampled min/max/mean over time, range band, change over the interval, meaningful aggregation across entities |
| Histogram | Heatmap of observation rates for counter histograms | p50/p95/p99, mean observation value, observation rate/count, fraction below a threshold |
| Summary | Exporter's existing quantile lines | Mean from sum/count, observation rate; keep quantiles separate per exporter |
| Untyped | Explicit raw-value view with unknown-semantics warning | Require a recipe before applying rates, aggregations, or units |
| Boolean or enum gauge | State timeline and current named state | Transition markers, observed state occupancy/availability with gaps treated as unknown |
| Timestamp gauge | Relative age with exact timestamp on hover | Absolute event time or age trend |
| Info gauge | Metadata table and optional label enrichment | Entity annotations and tooltips |

Gauge min/max describe sampled values, not unobserved peaks between scrapes. Histogram percentiles are estimates; exact observation minimum/maximum generally cannot be recovered from ordinary buckets. Summary quantiles cannot generally be combined across instances or computed at an unexported percentile. Quantiles across sampled gauge values represent a different distribution from per-event latency quantiles. Counter histograms require rates before aggregation; gauge histograms represent a current distribution and must not receive that counter transform. [Prometheus metric types](https://prometheus.io/docs/concepts/metric_types/), [histograms and summaries](https://prometheus.io/docs/practices/histograms/)

Units select display formatting after the semantic transform: bytes become humanized byte sizes/rates, durations use two adjacent time units, fractions become percentages, and epoch timestamps become ages. An exporter-specific scale may normalize unconventional units before display. For example, each reported NVMe data unit represents 1000 × 512 bytes, so `nvme_data_units_written_total` is scaled by 512,000; its rate has units bytes/second. This conversion retains the counter's device-reported precision.

### Mandatory namespace isolation

The dashboard backend constructs PromQL from the resolved dashboard/chart plan. The namespace is the object's `metadata.namespace`, matched to the canonical URL; it is never a request parameter, variable, or editable query option. Every metric selector receives an exact `namespace="<object namespace>"` matcher before rate, aggregation, histogram conversion, or state decoding. Standalone charts use their own namespace; dashboard references must resolve to that same namespace.

For example, `/observability/chart/api-rate` compiles to:

```promql
sum by (method) (
  rate(http_requests_total{namespace="observability",cluster="production",service="api"}[5m])
)
```

The histogram example below has the same mandatory namespace constraint. Enforce it on every selector in every generated expression, including histogram sum/count/buckets, native histograms, freshness queries, variables, and any future joins. Conflicting namespace matchers or namespace variables fail validation. No regex namespace selection, missing-label fallback, cross-namespace union, or caller-supplied PromQL is allowed. Samples without the required label are excluded.

The `namespace` metric label must come from trusted ingestion configuration. Exporter-supplied labels cannot override the owning Kubernetes namespace. Cluster-level metrics without namespace ownership are unavailable in tenant dashboards. Recording rules used by tenant dashboards must preserve trustworthy namespace provenance and cannot relabel a cross-namespace aggregate into a tenant's scope. Query construction alone cannot repair untrusted ingestion or recording rules.

DataSource mandatory matchers such as `cluster="production"` add constraints; they cannot replace namespace isolation. Its endpoint, credentials, Prometheus CR reference, and publication identity are operator-controlled and validated together so a permitted CR cannot be paired with a different upstream. This design assumes the Prometheus Operator CR exists; a non-Operator backend needs a separately designed authorization resource rather than silently skipping the `query` check.

### Histograms

Support both classic and native histograms through an explicit `encoding` field. Native definitions name a single histogram metric. Do not silently switch encodings or combine both representations, which could double-count observations.

For classic histograms, a request-rate heatmap starts from:

```promql
sum by (le) (
  rate(http_request_duration_seconds_bucket{namespace="observability",service="api",cluster="production"}[5m])
)
```

Bucket counters are cumulative across upper bounds. The renderer adapter converts adjacent cumulative rates to interval rates, retaining the first interval's lower-bound policy and the overflow bucket. It never paints cumulative values directly as independent bands. For known nonnegative observations, the first lower bound is zero; otherwise it is explicitly configured or displayed as an underflow band. `+Inf` is a separately labeled overflow band, not an infinite-height rectangle. Tiny negative differences from floating-point error can be clamped with a warning threshold; material nonmonotonicity is an error.

Native histograms pass through `rate` and an adapter that understands bucket boundaries, zero buckets, and schema changes. The normalized result contains explicit intervals and observation rates. Native query results require decoding histogram samples, rather than only float sample arrays. [Prometheus native histogram specification](https://prometheus.io/docs/specs/native_histograms/)

Use a stable bucket grid for a chart revision. Aggregate classic histograms only across compatible bucket layouts. Initially, incompatible layouts fail visibly; native exponential layouts may be reduced to a compatible coarser schema using the defined histogram rules. Any further rebinning must disclose approximation and preserve total mass. A log y-axis requires positive finite boundaries; zero, negative, and overflow observations use labeled side bands or a linear scale.

Color defaults to observations/second in each interval, clearly labeled. Probability and density modes can be added as explicit recipes; unequal-width buckets make those meanings different. Quantile recipes use `histogram_quantile` over correctly aggregated bucket rates for classic histograms, and over aggregated histogram rates for native histograms. Preserve `le` for classic aggregation. Summaries may expose their existing quantiles as gauge-like lines but cannot be reconstructed into a heatmap or generally merged across instances. [Prometheus histogram guidance](https://prometheus.io/docs/practices/histograms/)

### Gauges and discrete states

Gauges support line, step line, and current-value recipes with optional bounds and thresholds. Missing, nonfinite, and stale data render as gaps or “unknown,” never as zero. Thresholds are visual annotations, not alert rules.

State definitions use either `numeric` decoding, such as `0=down`, `1=starting`, `2=ready`, or `oneHot` decoding, such as `service_state{state="ready"} 1`. One-hot definitions declare their state label, active value, and entity labels. Exactly one active state is valid by default; zero active states, conflicting active states, and unrecognized values have distinct unknown/conflict displays. Bitsets require a separate future semantic type.

Transitions use sample boundaries without tweening through invented states. Prometheus samples only reveal observed transitions; a timeline cannot recover state changes between observations. Show that temporal resolution in the chart metadata. Ordinary range evaluation can repeat samples through lookback, so freshness checks use source sample timestamps, with a companion timestamp query where necessary, and a declared maximum sample age.

## Variables and composition

### Suggested metadata enrichment from info metrics

Discover metadata relationships from label sets and observed cardinality, rather than requiring a hand-written join for every exporter. The result is a proposed label enrichment, not a numeric operation. Metric names ending in `_info` are candidates; gauge metadata, current value 1, and stable descriptive labels strengthen that evidence. Name similarity helps rank candidates but does not establish a relationship.

1. Search info metrics in the same data source and effective scope. First search the same exporter/provider, then consider other providers with a compatible entity identity. Do not issue an unscoped metadata query or broaden the chart's namespace scope.
2. Separate identity labels from descriptive labels and scrape plumbing. Prefer existing entity keys such as cluster/node, namespace/Pod UID, namespace/pod/container, or exporter/device/disk. Labels such as model, firmware, serial, architecture, and kernel release are proposed additions. A shared exporter namespace or Pod name is not proof that two metrics describe that Pod.
3. Generate bounded candidate key tuples from shared, nonempty identity labels. Preserve source/cluster/namespace scope even when those scope labels are constant. Use source discovery to distinguish exporter identities from the entities described by the measurements. Label aliases such as `node` and `nodename` are suggestions only until values and discovery evidence establish the mapping.
4. Verify the functional dependency **join key → one metadata payload**. Multiple chart series per key are expected: CPU modes or SMART attributes may all belong to one node or disk. Multiple conflicting info payloads per key make the join ambiguous. Missing keys never match other missing keys. Exact duplicate metadata can be deduplicated only when the added labels agree.
5. Measure coverage over distinct chart entities, collisions, freshness, new-label usefulness, and consistency across a recent time window. Report sampling limits; partial samples cannot certify uniqueness. A candidate needs useful new labels as well as matching keys. Never infer a relationship solely because one side currently has one series.
6. Present ranked suggestions with the metric name, join keys, proposed added labels, match coverage, and ambiguous/unmatched entity counts. A candidate can read “Add disk model and serial from smartmon_device_info; key job + instance + device + disk; 4/4 disk entities matched; no conflicting payloads.” These counts are evaluated for the active selection rather than hard-coded.

Generic candidate patterns include:

| Chart entity | Possible info metric | Candidate identity | Useful added labels |
| --- | --- | --- | --- |
| Node | `node_uname_info` | Same-exporter job/instance, or verified cluster/node | Kernel release, machine architecture |
| SMART disk | `smartmon_device_info` | Job/instance/device/disk | Device model, serial number, firmware |
| NVMe device | `nvme_device_info` | Job/instance/device | Model, serial, firmware |
| Pod | `kube_pod_info` | Namespace/UID, or validated namespace/pod with lifecycle checks | Owning node, host IP |
| Container | `kube_pod_container_info` | Namespace/pod/container with matching Pod UID where available | Image, image ID |
| Application target | `target_info` or application `_info` | Verified service identity or job/instance | Build version, deployment metadata |

These are candidate shapes, not guaranteed mappings. In the live spike, SMART labels use `/dev/sda` while NVMe labels can use `nvme0n1`; stripping `/dev/` or joining controllers to namespaces requires verified device mappings. A heuristic must not join unrelated entities merely because their strings look similar.

Use a left enrichment in the backend: preserve every original series and sample value, attach selected metadata labels when the relationship is unambiguous, and retain unmatched series with an enrichment status. Avoid multiplying by an info vector by default, since an inner arithmetic join can remove unmatched series or change values. Descriptive labels never replace the stable series identity or overwrite existing labels; collisions require explicit renaming or omission. Revalidate uniqueness and freshness on updates and disable only the enrichment when it becomes ambiguous.

Current info metadata may describe a different incarnation of a resource than historical samples. Match by durable identifiers where possible, and evaluate metadata at the sample time for historical enrichment. Otherwise mark it explicitly as current metadata. Do not apply today's Pod image or disk serial to an older resource that reused the same name or device path.

Suggestions remain advisory. Accepting one pins the chosen metric, key mapping, and added labels in declarative chart configuration; it does not let the client submit arbitrary PromQL. Added labels are shown in tooltips or a compact entity header by default, while legends retain the existing denoising rules. The discovery spike implements a bounded same-job experiment with current metadata; cross-provider relationships, persistence, and historical ownership are future work.

With a Thanos query layer, `cluster` and `region` external labels participate in identity, selectors, and cache keys whenever present. A join cannot silently drop either label or infer missing scope from a shared job/instance string. Duplicate replica metadata can collapse only when its descriptive payload agrees; disagreeing replicas disable enrichment. Numeric-series deduplication remains the query layer's responsibility, using its configured replica labels. Partial store responses cannot establish uniqueness. [Thanos query documentation](https://thanos.io/tip/components/query.md/)

Dashboard variables are typed bindings, not text substitution. Initially support a fixed choice list or label values from a specified data source and metric selector. Each variable declares its target label, default, allowed values or pattern, and whether multiple selections are allowed. Single selections compile to equality; multiple selections compile to escaped regex alternatives. No implicit “all data” value exists.

Only declared chart bindings accept variables. A variable cannot change the data source, metric name, query transform, required label scope, or authorization policy. Label-value discovery receives the same mandatory scope and access checks as chart queries.

Resolve settings in this order: recipe defaults, metric defaults, chart configuration, then permitted dashboard bindings. Conflicting type or security constraints fail; they are never overwritten by precedence. The resolved dashboard revision hashes all transitive configuration, including data source policy and recipe versions.

## Layout contract

A layout is a tree containing `stack`, `row`, and chart leaves. A stack takes full width and places children vertically. Rows preserve child order and form lines greedily from each child's `minWidth` plus gaps. A child wider than the viewport occupies its own line and shrinks to available width.

For each fitted line, reserve each child's minimum width, then distribute the remaining space in proportion to positive `weight`. For two children with minimum widths 480 and 280, gap 16, and weights 2:1, a 1076-pixel row leaves 300 extra pixels: final widths are 680 and 380. At 700 pixels, the children wrap onto separate lines. This defines weight as a share of spare width, not an absolute width ratio.

Charts in one row line share its height, using the largest requested child height. Stacks grow naturally. Layout has bounded nesting depth and no absolute positioning. A deterministic layout function computes rectangles from the tree, viewport, fonts, and theme; the browser and export renderer use the same function. Dashboard image exports specify a viewport width and either natural content height or an explicit fit-to-frame mode with a minimum readable font size. Oversized dashboards require pagination or a larger output, rather than silently dropping charts.

## Runtime architecture

```mermaid
flowchart LR
  Git[GitOps YAML] --> Kube[Kubernetes API]
  Kube --> Controller[Reconciler and validator]
  Controller --> Plan[Resolved dashboard revision]
  Browser[Modern browser] --> Gateway[Authentication and authorization]
  Legacy[Legacy browser or media player] --> Gateway
  Gateway --> Engine[Query scheduler and subscription hub]
  Plan --> Engine
  Engine --> Prom[Prometheus HTTP API]
  Engine --> Frames[Normalized frames]
  Frames --> Browser
  Frames --> Render[Scene renderer and optional video encoder]
  Render --> Legacy
```

Start with one Go service containing the reconciler, HTTP backend, scheduler, and subscription hub, plus a TypeScript UI and shared scene/layout package. Keep the media encoder as an optional worker process with independent resource limits. A sandboxed headless renderer can execute the shared drawing package for exports without loading the application UI or fetching arbitrary URLs. Revisit a native renderer if measured throughput justifies another rendering implementation.

Kubernetes resources hold persistent configuration. Query frames and encoded outputs are bounded, disposable caches. No application database, Redis, or message broker is required initially. Multiple replicas independently watch configuration and serve clients; per-replica deduplication is sufficient for the first release. Reconnects can land on another replica and receive a fresh snapshot. Shared cookie encryption keys support browser sessions across replicas; temporary OIDC tokens remain backend-owned and encrypted in the session representation or a replaceable session store.

### Reconciliation and validation

CRDs use structural schemas, enum validation, limits, and CEL checks for local invariants. The reconciler handles reference resolution, cycle detection, metric/recipe compatibility, and compiled query checks. Publish `observedGeneration`, `Ready` and `ReferencesResolved` conditions, and precise field errors in status. These are standard capabilities of Kubernetes custom resources. [Kubernetes CRD documentation](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/)

Configuration updates compile into an immutable revision and become visible atomically per dashboard. Missing references or an invalid new revision produce an explicit unavailable state; do not quietly serve stale configuration. Deletions and access-policy changes revoke access immediately, independently of successful query compilation. Query-time data source failures preserve the last successful data with an obvious stale marker.

Kubernetes RBAC controls authorship and authenticated viewing. The backend delegates viewer and Prometheus query decisions to the Kubernetes authorizer with `SubjectAccessReview`; its own ServiceAccount read permissions never stand in for viewer permissions. Defining a data source or publishing public access is privileged; namespace authorship is a trust boundary. Never attach ownership references to shared recipe or metric resources that would garbage-collect them when one dashboard is deleted.

## Live data and smooth rendering

Prometheus supplies instant and range queries over HTTP, so “no refreshing” refers to the viewer experience. The scheduler queries upstream at a configured cadence and pushes updates over one same-origin Server-Sent Events connection per dashboard. It does not assume a Prometheus changefeed. [Prometheus HTTP API](https://prometheus.io/docs/prometheus/latest/querying/api/)

On subscription, send a snapshot containing revision, time range, evaluation step, series identity, units, sample timestamps, freshness, and warnings. Subsequent events contain sequenced append, correction, expiry, and status operations. Reconnect resumes from a bounded event buffer using the last event ID; an expired cursor or revision mismatch triggers a new snapshot. Bound client queues and disconnect slow consumers before they exhaust memory. Heartbeats expose transport health separately from upstream data freshness.

Choose the range-query step from visible time span and horizontal resolution, subject to per-source and global point limits. Choose the automatic rate window as at least four declared scrape intervals and at least one query step; expose the resulting window. Query a recent overlapping window on each update so late scrapes can replace prior evaluations. Periodically reconcile the visible range within budget. A relative dashboard advances against server time; an absolute historical dashboard stops querying once complete.

Deduplicate identical authorized plans and fan out their frames. Cache keys include namespace, backing Prometheus CR identity/UID, mandatory scope, source/credential revision, expression, step, time bounds, and result policy. Authorize the caller before every cache hit or subscription attachment; shared cached data is never evidence of a query grant. Identical visible PromQL under different security contexts must not accidentally share data. Reject excess series or points with a visible limit error; do not silently truncate a heatmap or state set.

Use Canvas for dense heatmaps and time-series marks, with SVG or HTML for axes, labels, legends, focus targets, and accessible descriptions. Both consume a shared scene model that also drives SVG and raster export. A pure SVG adapter can serve small charts, but there is no requirement to maintain thousands of animated DOM nodes.

Render interaction at the device's frame cadence, independent of sampling cadence. Smoothly translate the time viewport and use short transitions for geometry or axis changes. Animate presentation, never fabricate new measurements; states jump at their observed boundary and data gaps remain visible. Preserve stable series colors and keys. Respect reduced-motion preferences, pause off-screen drawing, and keep the last good frame visible through reconnects with a stale indicator. Provide keyboard navigation, text summaries, and a table view of values.

## Images and legacy displays

All output routes use the same resolved dashboard, query plan, authorization, theme, and scene model. Image generation must not require an interactive browser login on the viewing machine.

| Output | Route shape | Intended client |
| --- | --- | --- |
| Dashboard UI | `/{namespace}/dashboard/{name}` | Modern browser |
| Chart UI | `/{namespace}/chart/{name}` | Modern browser |
| Dashboard PNG or SVG | `/{namespace}/dashboard/{name}/render.{format}` | Whole-dashboard snapshots |
| Chart PNG or SVG | `/{namespace}/chart/{name}/render.{format}` | Individual-chart snapshots |
| Legacy HTML | `/{namespace}/dashboard/{name}/legacy` | IE on Windows XP and Firefox 3.5 |
| MJPEG | `/{namespace}/dashboard/{name}/stream.mjpeg` | Tested compatible players and browsers |
| MPEG transport stream | `/{namespace}/dashboard/{name}/stream.ts` | mpv and tested MPlayer builds |
| Live data | `/{namespace}/dashboard/{name}/events` | Authorized SSE subscription |

Provide equivalent legacy, stream, and event suffixes for charts. Paths map directly to namespace, resource kind, and resource name; decode and validate each segment once and never infer namespace from a label or a separate query parameter. Dashboard panel routes use `/{namespace}/dashboard/{name}/panel/{panelID}` with the same rendering suffixes. Stable, unique panel IDs are required when externally addressable.

Dashboard `get` grants access to its composed panels, including referenced charts, without requiring separate `get` on each underlying chart. Every backing Prometheus still needs a `query` grant. Standalone chart routes require `get` on that chart plus its Prometheus `query` grant. Reading a dashboard does not grant raw access to data sources, Secrets, arbitrary expressions, or other charts. A public dashboard exposes its scoped panel routes, not the standalone routes of referenced charts.

Render options include bounded width, height, pixel ratio, theme, timezone, and time range. Relative-time images report their evaluation time and stale status visibly; absolute-time images are deterministic for a fixed data snapshot. Include response metadata for render revision and data timestamp. Fonts are packaged, text is escaped, SVG contains no scripts or external references, and raster dimensions and total area are capped.

The baseline legacy page uses simple HTML and PNG. A small ES3-compatible script loads the next PNG into a hidden image and swaps it only when loaded, leaving the old image visible on failures. This refreshes the image, not the page. A no-JavaScript page offers static images and an optional timed page reload. IE support is based on PNG, not assumed SVG, Canvas, or MJPEG behavior.

MJPEG is an optional continuous-image transport, not a universal IE solution. For mpv and MPlayer, offer an MPEG-TS profile with an explicitly chosen codec; start with MPEG-2 video for older decoders and optionally H.264 for newer players. Validate container, codec, reconnect behavior, and command-line options against the actual player builds. Example target invocation: `mpv https://dashboards.example/observability/dashboard/api-overview/stream.ts`.

Firefox 3.5 supports Ogg Theora video, making a low-frame-rate Ogg stream a possible later compatibility profile; that does not establish compatibility for IE or every media player. [Mozilla Firefox 3.5 release documentation](https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/3.5)

Default image cadence is five seconds; video may interpolate viewport movement at 10–15 frames/second without increasing Prometheus query cadence. Encode one stream per authorized render profile and fan it out. Bound subscribers and encoder profiles, terminate idle encoders, and restart lagging clients at a decodable boundary. Never allocate a new unbounded renderer or upstream query loop per frame or subscriber.

Old clients may be unable to negotiate current HTTPS or OIDC. Keep the primary service's TLS policy modern. Use a separately configured compatibility gateway on a trusted display network for public dashboards or explicitly provisioned display credentials. Any HTTP leg is an explicit deployment decision. The gateway forwards only approved render paths; it never exposes a general Prometheus proxy.

## Authentication and public access

Installation configuration selects `auth.mode: oidc` by default or explicitly selects `anonymous`. OIDC mode must fail startup when required issuer/client settings are missing; it never falls back to anonymous. Recommend a backend-for-frontend model: Authorization Code with PKCE, tokens held by the backend, and a secure HttpOnly session cookie in the browser. Confirm this boundary before implementing authentication if independent API clients require delegated tokens. OIDC identifies users through an external provider. [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html)

Validate issuer, audience, signature, expiry, state, and nonce as appropriate. Identify users by `(issuer, subject)` and take group claims only from validated provider responses. Use CSRF protection for state-changing session operations. There is no local password system.

### Kubernetes resource and query authorization

Use standard `get` for viewing. Kubernetes' built-in `view` is a ClusterRole, not a standard read verb. Offer an aggregated ClusterRole that adds `get`, `list`, and `watch` on Anafarg dashboards and charts to `view`; a namespace RoleBinding to `view` then grants access in that namespace. Explicit Roles can restrict `get` with `resourceNames`. [Kubernetes RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)

A protected request is allowed only when both gates pass:

1. `get` on the requested `dashboards.anafarg.io` `dashboards` or `charts` resource, in the URL namespace and with its exact resource name.
2. **`query` on each backing `monitoring.coreos.com` `prometheuses` resource**, in the Prometheus CR's namespace and with its exact resource name. This is an application-defined verb reviewed through Kubernetes authorization; it does not itself create a Prometheus HTTP API permission or network proxy.

The query grant whitelists an instance, not namespaces of metric data. Someone with `get` on a dashboard in `observability` and `query` on `monitoring/platform` can query only the generated `namespace="observability"` plan. A `query` grant alone cannot open a dashboard; `get` alone cannot fetch its metrics. Do not treat ordinary `get` on a Prometheus CR as `query`, and do not add `query` to the aggregated `view` role. Explicitly grant it through a RoleBinding in the Prometheus CR's namespace.

Use `SubjectAccessReview` for the verified viewer identity; send the mapped user, groups, and resource attributes. The service is trusted to submit reviews and needs `create` on `subjectaccessreviews.authorization.k8s.io`. It does not need general user impersonation. Do not use `SelfSubjectAccessReview` with the backend's ServiceAccount, which would check the backend instead of the viewer. An example of the second gate is:

```yaml
apiVersion: authorization.k8s.io/v1
kind: SubjectAccessReview
spec:
  user: oidc:alice
  groups:
    - oidc:platform-operators
    - system:authenticated
  resourceAttributes:
    group: monitoring.coreos.com
    resource: prometheuses
    namespace: monitoring
    name: platform
    verb: query
```

Allow only an explicit successful authorization result. Denials fail with 403; authorizer errors fail closed with an unavailable response and never fall back to the service identity. The backend performs authorization reviews even when configuration comes from its informer cache. [SubjectAccessReview API](https://kubernetes.io/docs/reference/kubernetes-api/definitions/subject-access-review-v1-authorization/)

Map validated OIDC claims to the same username and group conventions used by cluster RoleBindings, including issuer-specific prefixes. Reject mappings into reserved `system:` identities and groups; add only `system:authenticated` for a valid human session. IdP credentials remain backend-owned; an ID token is not forwarded to Prometheus or assumed to be a Kubernetes API access token. [Kubernetes authentication](https://kubernetes.io/docs/reference/access-authn-authz/authentication/)

Resource listing is separate from viewing: namespace discovery pages require `list` on the relevant CR kind, then filter each entry by named `get` and its backing `query` grants. Users with only named `get` use direct URLs. Do not require broad `list namespaces` or all-namespace list permissions just to open a known URL. Dashboard variable endpoints inherit the same checks.

### Public dashboards and anonymous installations

Dashboard access modes remain `authenticated` and `public`, with `authenticated` as the default. Remove application-specific `allowedGroups` or subject ACLs; RoleBindings express those grants. Public dashboards accept requests without an OIDC session and deliberately publish the same fixed, namespace-scoped results for every viewer.

Publication requires operator permission in the source and a dedicated `publication.queryServiceAccountRef`. The backend reviews `query` on every backing Prometheus CR for that publication ServiceAccount, represented as `system:serviceaccount:<source namespace>:<name>` with the corresponding ServiceAccount groups. This is a separate identity checked by authorization, not an impersonated HTTP call or a grant to `system:anonymous`. If the publication identity lacks `query`, the public dashboard serves no metrics, even if the backend or a signed-in visitor has permission. This keeps public content identical across visitors and makes the Prometheus whitelist effective for public views too.

Public access bypasses the viewer's resource `get` check only for the explicitly published dashboard and its panel outputs. Creating or changing public access requires a separate application-defined `publish` permission on that named dashboard, enforced by admission on Kubernetes writes as well as any future application write API. Ordinary `update` permission cannot safely enforce field-specific publication restrictions by itself. DataSource editing and choosing the publication identity remain operator privileges. The public ServiceAccount is only a query identity; it is not a general resource reader.

| Installation mode | Dashboard policy | Outcome without a session |
| --- | --- | --- |
| OIDC | Authenticated | Sign-in for HTML; 401 for data and media |
| OIDC | Public | Published output if source policy and publication `query` checks pass |
| Anonymous | Public | Same published output and checks |
| Anonymous | Authenticated | Denied because no identity can be established |

Anonymous mode disables interactive identity; it does not make every dashboard public. Public routes bypass login redirects. APIs and media routes return status codes rather than login HTML. Public variable choices, legends, errors, and image labels are published data; they never provide arbitrary query or general label-discovery access.

Recheck `get` and all `query` grants on requests, reconnects, and dashboard/source revisions. For live SSE and media streams, use authorization leases of at most 15 seconds and re-review both gates before renewal; close on denial, unavailable authorization, or lease expiry. Cache positive authorization results no longer than the lease. A revoked RoleBinding therefore stops an established stream within that documented bound. Public access changes invalidate streams immediately when observed. Re-authorize every recipient even when query frames or video encoders are shared.

For private unattended displays, prefer a device identity authenticated through a trusted gateway with its own resource `get` and Prometheus `query` grants. Any optional signed display URL must be a bounded delegation from an authorized principal: include the parent identity, dashboard, variables, allowed outputs, and expiry, and recheck the parent's two gates throughout use. It cannot outlive RBAC revocation or broaden namespace scope. Redact signed credentials from logs and disable referrers.

Protected images use private/no-store cache controls. Public images may use short cache lifetimes, but default to no-store where immediate revocation is required; downloaded images cannot be recalled. Cache entries include access-policy revision, and changing a dashboard from public to private invalidates render caches and terminates active streams. Do not grant a public CDN cache lifetime longer than the accepted revocation delay.

## Kubernetes operation and resource limits

Deploy the service through a chart or Kustomize bundle with a ServiceAccount, least-privilege watches for the configured namespaces, CRD status update permissions, narrowly scoped Secret reads, and authorization-review permission. Read backing Prometheus CR metadata only where configured; the backend's ability to reach Prometheus never substitutes for a viewer `query` review. Run replicas as a Deployment behind a Service and the cluster's ingress or Gateway API integration. Keep endpoints, issuer, audience, trust roots, namespaces, and budgets in runtime configuration; no cluster-specific endpoint is compiled into the image.

Secret rotation invalidates affected connections and cache entries. Outbound network policy permits only configured Prometheus endpoints, identity endpoints, and necessary Kubernetes access. Data source URLs and renderer inputs are operator-controlled; enforce allowed destinations, restrict redirects, and isolate media workers so a dashboard cannot turn rendering into arbitrary network access.

Bound dashboard depth, chart count, points, series, buckets, query concurrency, time range, export area, encoder CPU, and per-viewer streams. Apply per-source and global budgets as well as per-request limits. Deduplication prevents a popular public dashboard from multiplying identical queries, while admission control bounds distinct variable and render combinations.

Expose metrics for upstream query latency/errors, cache reuse, active subscriptions, render latency, encoder utilization, stale frames, and rejected work. Structured logs include dashboard revision and query-plan identifiers without tokens or credential-bearing URLs. Readiness requires usable configuration caches; liveness does not depend on Prometheus or the IdP being reachable. Drain connections on termination and let clients reconnect to another replica.

## Delivery and validation

1. **Declarative vertical slice:** CRDs, reconciliation/status, data source adapter, metric compiler, stacked dashboards, counter/gauge/state charts, OIDC/public policy, and chart/dashboard PNG output.
2. **Complete metric and layout support:** classic and native histogram heatmaps, quantiles, weighted rows, typed variables, shared scene model, and responsive browser interactions.
3. **Continuous delivery to displays:** incremental SSE with overlap corrections and replay, animated viewport, legacy HTML, MPEG-TS, optional MJPEG, and display credentials.
4. **Operational hardening:** replica failover, bounded work under load, policy revocation, encoder isolation, and compatibility testing on the actual legacy devices.

Validate the compiler against a real Prometheus using fixtures for counter resets, sparse scrapes, missing/stale gauges, classic bucket conversion, native histogram schema changes, and conflicting state samples. Compare the resulting values with direct PromQL evaluations rather than only snapshotting generated query strings.

Use shared scene fixtures to compare browser, SVG, PNG, and video frames at the same evaluation time and dimensions. Verify wrapping and weights with narrow, wide, and export viewports. Test slow subscribers, replay expiration, late data corrections, and restart recovery. Exercise the complete authorization matrix across HTML, SSE, chart exports, dashboard exports, variables, caches, and active stream revocation. Include `get` without `query`, `query` without `get`, named resource grants, an unauthorized second Prometheus on one dashboard, public publication identities, spoofed identity headers, and RBAC revocation during a shared stream. Assert every compiled selector includes the exact object namespace; test variable, histogram, state, recording-rule, and cache paths for cross-namespace leakage.

Acceptance requires a dashboard with all four semantic types to remain mounted while new data arrives, produce readable individual and complete PNGs, and display through the PNG path on the chosen Windows XP browser plus a continuous stream on the chosen mpv/MPlayer builds. Legacy browser acceptance includes a stable image during update and upstream failure; smooth animation is a modern-browser and video capability, not a promise for five-second PNG replacement.

Before implementation, settle the OIDC session boundary, initial legacy device/player versions and network transport, and target workloads for sizing. A useful initial benchmark is 12 charts across a one-hour window, 50 concurrent viewers of one shared dashboard, and a 1280×720 video output at 10 frames/second. These are benchmark inputs, not measured capacity claims. Target smooth 60 Hz interaction on the reference modern client and cached PNG delivery within one second; record hardware, query load, and encoder cost with results.
