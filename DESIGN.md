# Anafarg declarative metrics dashboard design

Anafarg is a focused Grafana replacement for Prometheus metrics, configured through Kubernetes resources. It provides standard visualizations for counters, gauges, histograms and discrete states. It serves a browser UI, embeddable components for Driftmower, and server-rendered output for old browsers, media players and Linux framebuffers.

The central abstraction is **Prometheus → discovered charts → stacked dashboard**. Discovery infers each metric family's type and its fixed chart. Building a dashboard means choosing discovered charts, labels and optional info enrichment, not writing PromQL or arranging a pixel grid.

Status: the Go service implements cluster-scoped kinds, discovery, the typed compiler with selector enforcement, tenant scoping, incremental queries, the shared SVG/raster renderer (raster in `anafarg-fb`), the browser UI and embed components, dashboard links (public and unlisted, cluster and namespace scoped), the framebuffer helper, classic and native histogram heatmaps, and the metric explorer. The following are planned and marked as such below:

- namespaced kinds
- the alerts source
- the SSE live stream
- MPEG-TS and Ogg video
- CRD status reconciliation for charts and dashboards

## Scope and principles

- **Configuration:** YAML is the source of truth. Kubernetes API validation, RBAC and GitOps manage configuration.
- **Defaults:** standard metric semantics determine them. Overrides cover units, aggregation, grouping, thresholds, colors and a few visual options.
- **Layout:** dashboards stack vertically. Charts declare their minimum width; rows wrap and distribute width proportionally by weight. Stack weights scale preferred heights.
- **One renderer:** a single Go renderer draws every output, so a chart looks the same in a browser and on a wall screen driven by `anafarg-fb`.
- **Authentication:** OIDC with Kubernetes RBAC is the default. Dashboards are private; separate link resources publish them publicly or by unlisted URL. An installation can instead run anonymously.
- **Pure Go:** no cgo or C libraries. The browser UI has no build step. At the user’s explicit request, geographic charts vendor the shared MapLibre renderer for interactive 2D/3D; other views remain dependency-free. Native SVG/raster exports retain a projected coordinate renderer.

Out of scope: alert management, logs, traces, plugins, dashboard scripts, drag-and-drop authoring, arbitrary CSS and Grafana JSON compatibility. Prometheus remains responsible for collection, storage, recording rules and alerting. Complex expressions are exposed through recording rules rather than by growing the chart language indefinitely.

## Resource model

API group `anafarg.codemowers.io/v1alpha1`.

| Kind | Scope | Responsibility | Status |
| --- | --- | --- | --- |
| `DataSource`, `ClusterDataSource` | Namespace / Cluster | Prometheus-compatible backend, tenancy, credentials and optional finite archive catalog; one shared spec | Implemented |
| `ClusterChart` | Cluster | Render discovered families: selection, matchers, aggregation, top-N, derived values, info joins, view, legend, colors | Implemented |
| `ClusterDashboard` | Cluster | Stack charts into a layout; variables with host context; time defaults; colors; whether namespaces may share it | Implemented |
| `ClusterDashboardLink` | Cluster | Publish a ClusterDashboard with a chosen scope (all series or namespaces) | Implemented |
| `DashboardLink` | Namespace | Publish a shareable ClusterDashboard, limited to the link's own namespace | Implemented |
| `Chart`, `Dashboard` | Namespace | The same specs for teams running their own Prometheus | Planned |

Charts and dashboards select a `DataSource` or `ClusterDataSource` through `dataSourceRef`, or reference a queryable Prometheus Operator resource directly through `prometheusRef`. The source kinds share one Go spec and generated schema; scope determines reference and Secret resolution. See [query backends and finite archives](docs/data-sources.md). Direct Operator selection remains:

```yaml
prometheusRef: {namespace: monitoring, name: prometheus}
```

That resource supplies everything a data source would:

- **Endpoint:** its governing Service (`spec.serviceName` or `prometheus-operated`), `routePrefix`, and `web.tlsConfig`. A namespace with several Prometheus resources needs `spec.serviceName`, because `prometheus-operated` selects them all.
- **External labels:** `cluster`, `region` and the replica label.
- **Monitors:** the scrape pools of its active targets map each job to the monitors behind it.

`PrometheusAgent` is not queryable and cannot be referenced. Installation configuration (`PROMETHEUS_URLS`) may override an endpoint, and supplies the default Prometheus and query limits.

Metric definitions and chart recipes are not resources. Discovery reads Prometheus metadata, the series inventory and scrape targets. It groups families by job and infers one chart type per family: `rate`, `line`, `heatmap`, `state` or `info`. Exporter-specific knowledge lives in discovery and is versioned with Anafarg, for example:

- cAdvisor health codes
- one-hot state labels
- SMART attribute splitting
- NVMe byte normalization

Families that cannot be handled safely are reported as unsupported with a reason.

Label fixes belong to ingestion, not queries. Monitor relabelings derive `node` for probed hosts, strip `/dev/` from SMART devices, and add an NVMe `controller`. Query-time relabeling does not exist, so every chart, variable and join sees the same labels.

### Charts

A chart names discovered families as `{job, name}` exactly as the catalog lists them. Omitting `job` unions the named family across discovered jobs, including the empty job used by recording rules. The compiler expands this into exact job selectors with namespace authorization on every leaf; families with conflicting semantics fail closed. Its source is exactly one of:

- `metric`: one family.
- `series`: a same-unit overlay. Each entry is a family or a `combine`, with its own `match`, `where`, `aggregate`, semantic `role` and optional color/fill/stroke overrides. The `write` and `transmit` roles draw a series below the zero line, like the second side of a population pyramid: receive above, transmit below, each side stacking outward from zero. Axis, legend and tooltips show absolute values.

An overlay series can declare `optional: true`: an undiscovered metric omits that series with a warning, while required series, authorization failures and invalid configurations remain errors. Shipped ResourceQuota overlays use this because clusters without quota objects expose no quota series.
- `combine`: `difference`, `ratio` or `sum` of two families. `denominator: positive` drops empty denominators.
- `meters`: up to four used-of-capacity columns (`used` or `free`, plus `capacity`), one row per `aggregate.by` entity. Rows sort fullest first by their fullest meter. Each cell shows `used / capacity`, a percentage and a bar whose color interpolates through `colorScale` ratio/color stops. Defaults hold green through 80 %, reach yellow at 90 % and red at 95 %, staying red above that. For example: `colorScale: [{value: 0.8, color: "#2fb990"}, {value: 0.9, color: "#e8c33d"}, {value: 0.95, color: "#e5484d"}]`. Stops are strictly increasing ratios in 0–1, colors are `#rrggbb`, and the first/last colors hold outside the scale.

Typed refinements replace PromQL idioms:

- `match`: structured matchers `eq | ne | re | nre | in | notIn`, escaped when compiled. `job` cannot be matched.
- `aggregate` and an optional `then` stage.
- `top: {count, at: end}`: a fixed series set ranked by the latest value. (YAML 1.1 parses a bare `n` key as `false`, so the field is `count`.)
- `where`: a semi-join on an active info or one-hot series (`== 1`), applied to the raw series before aggregation.
- `enrich`: a backend left join that adds info labels.
- `view`: `cumulative` counter value, or a `latest` table.
- `top: {minShare: 0.05, at: end, others: true}` keeps series contributing at least 5% of the latest total and sums smaller series at every timestamp into a neutral `Others` band. An optional `count` can also cap the number shown; it requires a stacked single-query chart. `hideZero: true` omits lines with no nonzero finite samples across the selected range. `stateOrder` sorts state rows by their latest decoded state, then name.
- Presentation: `stack`, `legend`, `columns`, `unit`, `min`, `max`, `thresholds`, `colors` and `colorBy`.

An optional `type` asserts the discovered type; drift or a vanished family fails only that chart. Without `aggregate` and `top`, a chart shows the 12 series with the largest latest value and states the limit.

### Dashboards

A layout leaf references a `ClusterChart` (`chartRef`) or embeds the chart schema inline (`chart:`), inheriting the dashboard's `prometheusRef`. Omit `id` for a referenced chart: its panel identity is the chart name. Inline charts need an explicit ID; use an override only when placing the same chart more than once in a layout. Other items are:

- `row`: children placed side by side.
- `heading`
- `catalog`: every matching discovered family of a job, with default charts.

Variables are typed label bindings, not text substitution. Each declares:

- `label`, plus an optional `title`
- `context`: the host dimension it represents (`cluster`, `region`, `namespace`, `node`, `pod`, `workload`, `container`, `device`)
- `required`, `multi` and `default`
- the source of its values: fixed `values`, or a `source` family

Values come from label discovery under the viewer's tenant scope.

Variables only add matchers: one value compiles to equality, several to an escaped alternation. A chart whose series lack the label is reported as not filtered by it. Pinning a label with `match` and binding it with a variable fails validation. Missing required variables show "Choose a namespace" instead of unfiltered data.

`cluster` and `region` are Prometheus external labels. They exist only above a single Prometheus (Thanos, federation), so locally they select nothing. A value matching the Prometheus' external label is accepted; any other value marks panels "Not in this cluster". Embedders bind them by choosing which Anafarg to call; the UI hides them.

Series colors come from a hue wheel in OKLCH, a perceptually uniform space, so every hue has the same lightness and chroma in both themes. Colors follow hue(i) = 145° + 120°·m(i mod 3) + 120°·vdc(⌊i/3⌋), where m = (0, 2, 1) and vdc is the van der Corput sequence 0, ½, ¼, ¾, …: a triad first (green, red, blue, about 120° apart), then each further triad halves the remaining gaps (60°, 30°, 15°, …), so N colors are never closer than about 120°/N. Yellows get extra lightness so they do not turn olive. `colorBy: [node]` hashes the label values mod 12 into the first 12 colors, which are at least 30° apart: two entities differ clearly or not at all. The same node then has the same color in every chart, dashboard, export and Driftmower page, without coordination. Dashboard `colors: {node: {worker-1: "#e15759"}}` and chart `colors: {legend: color}` override it. A reference line (`dashed`) shares its entity's color; a mirrored series takes the opposite hue (OKLCH +180°) of the same entity's series above zero, so both sides of one node read as a pair. Without `colorBy`, a chart takes i = 0, 1, 2, … in legend order. Hash collisions are possible and are the price of global stability.

## Metric semantics and query compilation

| Type | Default | Query |
| --- | --- | --- |
| Counter | Rate line | `rate` before aggregation; `_seconds_total` rates show utilisation |
| Gauge | Line with latest value | Sampled values; aggregation only when declared |
| Histogram | Heatmap | Rate of each bucket, differenced into interval rates |
| State | Timeline with current state | Numeric decoding or one-hot labels |
| Info | Table | Instant query |

The rate window is at least four scrape intervals of the job, one step, and one minute. The step is chosen from the visible span and panel width (about one point per two pixels) from a fixed ladder: 15s, 30s, 1m … 1d.

Units describe source values; formatting rules are shared by `internal/units` and `ui/embed.js` (`ui/test_units.mjs` keeps them identical). Rates append `/s`. Rates of `_seconds_total` counters are utilisation and display as a percentage; other second rates read like `(1m 30s)/s`, and `_count` rates are dimensionless. Unit suffixes are matched after stripping `_total`, `_sum`, `_count` and `_bucket` (bytes, bits, seconds to years, ratio, percent, hertz, celsius, kelvin, volts, amperes, watts, joules, meters, grams). Numbers keep three significant digits and use only k/M/G… prefixes, never a milli prefix that reads like minutes or meters. Bytes use binary prefixes, and byte axes tick at powers of two. Durations use two adjacent units, carrying across boundaries, so 59m 60s is 1h. Ratios display as percentages and epoch timestamps as ages. Exporter scales, such as NVMe data units of 512,000 bytes, apply before display.

Missing, non-finite and stale samples are gaps, never zeros.

Boot and process-start timestamps (`*_boot_time_seconds`, `*_start_time_seconds`) render as horizontal runtime blocks. Pod incarnations are identified by UID and creation time using historical `kube_pod_info` and `kube_pod_created` from the same Prometheus. StatefulSets group by ordinal, DaemonSets by node, and Deployments by their ReplicaSet owner, with separate lanes for overlapping pod epochs. Sequential replacements reuse lanes; process restarts split blocks within an epoch. Runtime blocks show compact elapsed uptime at their right edge when it fits, measured from the actual start even outside the visible range. Hover shows pod UID, creation time, process start, uptime, node and ReplicaSet. Missing or unreadable ownership metadata falls back to pod/node identity; it never guesses a Deployment from a pod name. Auxiliary selectors are job-exact, namespace-scoped and monitor-authorized. Other timestamp gauges (`*_time_seconds`, `*_created`) chart their age at each scrape, compiled as `timestamp(m) - m`, a sawtooth of time since the last event (GC, reload, sync). Prometheus's own sample time is used so that a step finer than the scrape interval repeats a value rather than adding staleness. Ages read "55s ago", rounded to whole seconds past ten seconds; latest-value tables show the absolute timestamp as an age from now, with the exact time on hover.

Rate charts are smoothed by default when drawn. Low-volume counters make `rate()` jump between a few quantised levels (k events per window), so lines are averaged with a centred triangular window of a few minutes, scaled to the number of points and never crossing gaps. They are then drawn as monotone cubic curves, which do not overshoot. Legends, tooltips, headers and agent summaries keep the raw values. `smooth: false` disables it and `smooth: true` enables it for gauges; state charts stay discrete.

Per-node exporters are named by node. From Prometheus's own target metadata (no Kubernetes API), a job whose targets are all DaemonSet or host-network pods is node-scoped. When every series of a panel comes from those exporter pods, their `pod`, `namespace`, `container` and `instance` are hidden, and a missing `node` label is filled from the target's node. A DaemonSet reporting about other pods keeps their names.

Series names drop plumbing labels and labels that are constant across the panel. `instance` is hidden only when it maps one-to-one onto `node` or `pod` in the panel's series. Two exporters on one node keep their addresses, so series never become indistinguishable. Queries and joins still use `instance`; the explorer applies the same check, on live series, to its filters.

Rendering overrides, histogram statistics, state decoding and info enrichment are specified in [Metric visualization](docs/visualization.md).

## Authorization

### Modes

`AUTH_MODE` mirrors Driftmower:

| Mode | Identity | Reads |
| --- | --- | --- |
| `rbac` (default) | Verified OIDC, mapped exactly as kube-apiserver maps it (username/groups claims and prefixes; `system:` names rejected) | SubjectAccessReview for the viewer |
| `oidc` | Any verified OIDC login | Everything |
| `anonymous` | None, no identity provider | Everything |

A failed verification is an error, never a fallback to anonymous. Dashboard links behave the same in every mode.

Browsers use a backend-for-frontend session:

- Authorization Code with PKCE and nonce
- an AES-GCM sealed `__Host-` cookie, keyed from the client secret and therefore valid across replicas
- tokens that never leave the backend

In `rbac` mode the session expires with the ID token, so group changes apply on the next login. Embedders such as Driftmower send a bearer access token for Anafarg's audience. Optional `ALLOWED_CLIENT_IDS` restricts which clients may obtain one. `ALLOWED_ORIGINS` lists the origins that may call the API with CORS credentials.

### Cluster kinds

1. **View:** `get` on the ClusterDashboard, or on the ClusterChart for standalone embeds. The chart's `anafarg-viewer` ClusterRole grants it to `system:authenticated`; `resourceNames` can restrict it. A dashboard decides which metrics it exposes, so no monitor grant is needed.
2. **Namespace scope:** every selector gets `namespace=~"|ns1|ns2"`, listing only namespaces where the viewer may `list pods`. Series without a namespace (node metrics, cluster-scoped objects) stay visible to every viewer. Cluster-wide `list pods` removes the matcher. The label is the Prometheus resource's `spec.enforcedNamespaceLabel`, or `namespace` when it is unset.
3. **Discovery explorer and future namespaced kinds:** `get` on every monitor whose scrape pool produces a job.

The namespace label is only trustworthy when the cluster guarantees where it comes from. Anafarg relies on Prometheus Operator and admission for that rather than on its own monitor annotations:

- **`enforcedNamespaceLabel: namespace`** on the Prometheus makes the operator set `namespace=<monitor's namespace>` on every series of a monitor or rule outside `excludedFromEnforcement`. A tenant cannot publish series into another namespace. When it is unset, Anafarg still scopes by `namespace` but reports "namespace labels are not enforced" in the catalog warnings.
- **Trusted namespaces** (`excludedFromEnforcement`) host the cluster-wide exporters: kube-state-metrics, kubelet, node-exporter, Driftmower. Their series carry the namespace they describe. Exporters whose own target labels would otherwise leak in (kube-state-metrics and kubelet with `honorLabels`, node-exporter from its kube-system Pods) drop `namespace`, `pod` and `container` target labels, so node and cluster series have no namespace.
- **A default scrape class** renames jobs of monitors outside the trusted namespaces to `<namespace>/<job>`, so they cannot pose as a platform job such as `kube-state-metrics`; Anafarg's exact `job` matchers then name the real exporter.
- **Admission** (`monitor-namespace-integrity` in `../kube`) stops monitors outside the trusted namespaces from undoing that: no `honorLabels`, no `scrapeClass`, no relabeling or rule label that writes `job`, `namespace`, `cluster` or `region`, no `labelmap`, no cross-namespace `namespaceSelector`, no Probe `jobName`, no ScrapeConfig, and no credential files.

Scope is computed per identity:

- one SubjectAccessReview for cluster-wide `list pods`
- otherwise one review per namespace, run in parallel, over a namespace informer

Results are cached for at most 15 seconds. Authorizer errors deny with "unavailable", never falling back to the service identity.

### Enforcement

Every compiled expression is parsed with the Prometheus PromQL parser before it is sent. Every vector selector must carry:

- exactly one `job` matcher, which is an equality on a discovered job
- in `rbac` mode, exactly the viewer's namespace matcher

Further matchers on the namespace label are allowed because they only narrow. Since the leaves are scoped, aggregation, arithmetic, joins and subqueries cannot widen what is read. This is prom-label-proxy's principle applied per selector, at one enforcement point for every chart shape. Label-value lookups use the same checked selectors.

Ingestion integrity comes from the Prometheus resource and admission described above.

### Dashboard links

Dashboards are always private. A link resource publishes one without sign-in, so a dashboard is authored once and shared any number of ways. [docs/sharing.md](docs/sharing.md) is the full specification.

| Kind | Created by | May link | Reads |
| --- | --- | --- | --- |
| `ClusterDashboardLink` | Cluster administrators (`anafarg-cluster-link-admin`) | Any ClusterDashboard | `scope: {all: true}` unfiltered, or `scope: {namespaces: [...]}` |
| `DashboardLink` | Namespace admins (aggregated to `admin`) | ClusterDashboards with `sharing.namespaced: true` | Its own namespace only |

| Access | Route |
| --- | --- |
| `unlisted` (default) | `/d/TOKEN/` |
| `public` | `/public/NAMESPACE/NAME/`, with `-` as the namespace of a ClusterDashboardLink |

A link with namespaces has a strict boundary:

- **Forbidden charts:** a chart that reads any family whose series carry no namespace label (node-exporter, `kube_node_*`), or whose labels are unknown, renders "No access" with the reason in its layout slot. Its queries are never sent.
- **Exact matcher:** every other selector gets `namespace=~"ns1|ns2"`, without the empty alternative logged-in viewers get, and `Check` requires it. Families where only some series are labelled lose their unlabelled series.
- **Pinned variables:** `spec.vars` fixes dashboard variables and hides their pickers; URL parameters cannot change them. With one namespace, the namespace variable is pinned to it; with several, its choices are limited to them.

Tokens are 16 Base58 characters (no 0, O, I or l) derived as an HMAC of the link's kind, UID and `spec.rotation` under a key Helm generates once (`anafarg-link-key`). Edits keep the URL; deleting the link, changing `rotation` or replacing the key revokes it, and a recreated link gets a new URL. Anafarg reads no Secrets for links. `/links`, `GET /api/v1/links` and the link's own status (`kubectl get dashboardlink` shows ready, shown/total charts and URL) give the URL to whoever may `get` the link; reading a link is publishing it, so `view` and `edit` get no link permissions.

Link routes expose only dashboard outputs, never standalone charts or the API. Responses are `no-store` and pages send `Referrer-Policy: no-referrer`. Link frames never share cache entries with logged-in viewers, because the strict matcher is part of the compiled expression and the scope key.

## Rendering

```mermaid
flowchart LR
  Prom[Prometheus] --> Engine[Incremental query engine]
  Engine --> Frames[Frames JSON]
  Frames --> Scene[Go renderer: layout, axes, marks]
  Scene --> SVG[SVG: browser, embeds, render.svg]
  Scene --> Raster[Pure-Go raster in anafarg-fb]
  Raster --> Screens[framebuffer, Wayland, MJPEG/PNG/VLC network screens]
  Frames --> FB[anafarg-fb: same renderer → /dev/fbN]
```

One Go package draws through a small `Canvas` interface: rectangles, polylines, polygons, circles, text and groups. It has two backends:

- **SVG:** self-contained, with no scripts or external references, clip paths scoped per panel, and `data-*` attributes for hover.
- **Raster:** `golang.org/x/image/vector` anti-aliasing with consistent polygon winding, so overlapping strokes saturate rather than cancel.

Text is measured with embedded Inter 4.1 regular/medium TrueType faces in both backends, and browsers load those same self-hosted faces. The interface follows Driftmower’s Inter typography, JetBrains Mono code font and semantic light/dark surfaces, with a flat explorer: a straight sidebar divider, unboxed metric sections, and the type immediately after each metric title. Rendering controls are offered only in the metric detail view; listing previews keep the presentation selected there without showing comboboxes. Per-metric selections survive listing refreshes. Explorer title/type headers live in HTML and suppress the duplicate plot header. Inline SVG clipping IDs include the Prometheus, job and family identity, so repeated metric names from different jobs cannot share clipping paths. The navbar remains sticky at the top. Fonts and their SIL Open Font Licenses are bundled in `internal/typeface`; no CDN, frontend build step or native font library is required.

Design choices for readability:

- Single-series charts show the latest value in the header; multi-series charts list it per legend entry.
- Unstacked single series get a faint area fill. Stacked areas are translucent with a crisp top line.
- Gaps break lines; thresholds are dashed.
- A panel whose queries match no series on this Prometheus (spinning disks on a cluster without any) collapses to its title line with "no matching series", in the browser and the framebuffer helper alike. A layout line shrinks only when all its panels collapsed, and `scroll: false` dashboards give the freed space to the other lines. One set of ClusterCharts and ClusterDashboards can thus be applied to every cluster.
- The heatmap merges equal adjacent cells, which keeps the SVG small.
- Errors render inside the panel with a reason: "No access", "Prometheus unavailable", "Too much data", "Not in this cluster" or "Choose a value".

### Layout contract

A layout is a tree of `stack`, `row`, `heading` and chart leaves. Every chart and repeated group uses the same readability minimum of 24em; manifests do not specify widths. Rows wrap when another chart plus the 16-pixel gap would leave insufficient room. The minimum scales with the browser's inherited font size. A viewport narrower than one chart's minimum still gets a full-width chart without horizontal overflow. Extra space is divided by `weight` (default 1), respecting that shared minimum. Charts in a line share the tallest preferred height (default 280).

In a vertical stack, an item's `weight` multiplies its preferred `height` (or 280 by default): weight 2 has twice the height of weight 1 at the same base height. This also applies to a whole row in the stack; weights on that row's children control horizontal proportions. Collapsed panels and headings retain fixed sizes. Fit-to-screen layout preserves these proportions when distributing viewport height.

The browser uses flexbox (`flex: weight weight 0; min-width: min(24em, 100%)`). Exports and the framebuffer use `internal/layout`, resolving the same 24em rule against the default 14px UI font (336px).

```yaml
# ClusterDashboard.spec.layout
stack:
  - {chartRef: node-cpu}             # weight defaults to 1
  - {chartRef: node-memory, weight: 2}
```

A dashboard with `scroll: false` fills the screen instead of scrolling: every line's height is multiplied by the same factor so the layout ends exactly at the bottom of the viewport or frame, while widths, gaps, headings and text size stay unchanged. The browser re-fits on resize, and `anafarg-fb` uses the same fill layout for local and network screens. This suits wall displays.

For scrolling dashboards, `anafarg-fb` screens (framebuffer, Wayland and network screens) are paginated by `internal/render`; the browser keeps its flexbox layout and scrolls. A dashboard that fits, possibly laid out on a wider virtual canvas and scaled down uniformly to at most 75%, is one page. A taller one is split at full size into screen-sized pages: a section (a heading and the lines below it) that fits on a page is never split, a longer section fills the current page and continues on the next, split between lines with its heading kept on its first line, and a single line taller than a page is squeezed onto its own. The header shows "2/7", and pages take turns with the helper's other views.

### Browser

The UI is plain ES modules. `embed.js` is the library that both the Anafarg app and embedders load:

- **Panels:** inline the server SVG. Hover maps the pointer through the returned plot geometry onto the frame data. It shows a crosshair and a tooltip, and dims all but the nearest series.
- **Dashboards:** render the layout with flexbox, fill variable selectors lazily, and keep their state in the URL.
- **Refresh:** visible panels refresh at the dashboard's update interval through an IntersectionObserver, pausing in hidden tabs.
- **Resize:** panels re-fetch at the new width.

`<anafarg-chart>` and `<anafarg-dashboard>` are custom elements with Shadow DOM:

- **Attributes:** `src`, `name`, `vars`, `range`, `height` and `theme`. Variables bound in `vars` are hidden.
- **Authentication:** `getToken`/`token` supply a bearer access token; without one, the element falls back to an Anafarg session cookie through CORS credentials.

Planned: an SSE stream of append and correction events per dashboard, replacing per-panel polling, and a continuously scrolling time axis between updates.

## Live data and the incremental engine

Prometheus has no changefeed, so freshness comes from incremental range queries:

- **Step alignment:** `start` and `end` are multiples of the step, so earlier evaluations are identical on every query.
- **Recent window only:** a refresh queries `[last − (rate window + 2 steps), now]`. Late scrapes correct the overlapped points, and the fresh window is spliced into the cache.
- **Vanished series:** a series missing from the fresh window keeps its older points.
- **Full re-evaluation:** every 10 minutes, bounding drift.
- **Within one step:** the cache answers without querying.

A refresh at 15 s on a one-hour view therefore costs 3–5 points per series instead of 240.

The cache key is the exact compiled expression, which already embeds the viewer's tenant matcher, plus the source, step and span. Only viewers with the same scope share entries, and authorization runs before every evaluation. Instant queries cache per resolution. Limits reject excess series (2000) or points (11000) with a visible error rather than truncating silently. On an upstream failure, a panel serves its last good frame marked stale. Idle entries are swept after 15 minutes.

## Old clients and the framebuffer

The server serves browsers only: `/public/NAMESPACE/NAME/` and `/d/TOKEN/` load the modern app via `<script type="module">`, and `…/dashboard.json|svg` are the link's data and a standalone SVG. It renders no PNG, JPEG or MJPEG and has no TLS 1.0 listener. Clients that cannot run the app (Firefox 3.5 or Internet Explorer on Windows XP, old smart TVs, VLC, mpv) connect to an `anafarg-fb` on their LAN, which renders for them (network screens below).

`anafarg-fb` is a static Go binary (amd64, arm64, armv7) for Linux framebuffers:

- **Input:** it fetches `dashboard.json` from a public or unlisted link and renders locally at the framebuffer's resolution.
- **Density:** layout is in CSS-like pixels, rasterized at the display's density, about DPI ÷ 45 in quarter steps and at least 2, so text is twice a browser's size for reading from a distance (`-scale` overrides). Under Wayland, DPI comes from the `wl_output` physical size and mode of the monitor showing the window, at least the compositor's integer scale, and buffers use `set_buffer_scale` so text stays sharp. On a framebuffer, DPI comes from the connected monitor's EDID.
- **Output:** on a console, the Linux framebuffer: geometry comes from sysfs, and pixels are written as BGRA, RGBA or RGB565 with plain writes, so it needs neither ioctl nor cgo. Under Wayland, an xdg-shell window with shared-memory buffers in pure Go: fullscreen by default, borderless when windowed, resized frames redrawn immediately, F toggles fullscreen and Esc quits. Moving the pointer shows an exit button in the top-right corner of the screen under it for three seconds; clicking it quits like Esc. Local screens stay on (`-keep-awake`, default): each Wayland window carries an `idle-inhibit-unstable-v1` inhibitor (GNOME, KDE and wlroots honour it; `gnome-session-inhibit` is the fallback), and on a framebuffer console blanking and powerdown are switched off. With `-output none` the helper is a pure proxy for network screens and blocks nothing. Planned: an X11 output through pure-Go `xgb` for X sessions.
- **Selection:** `-var label=value` binds variables (`-list-vars` prints them with their values) and `-range` sets the span. `-url` takes display URLs or, on an anonymous installation, ordinary `/dashboards/NAME?var-…` links whose variables apply to that dashboard only.
- **Rotation:** views rotate: each `-url`'s dashboard, or each page of one taller than the screen. With several screens (monitors and network screens of one helper, in name order), a dashboard with at least as many pages as screens shows its pages side by side and fills its last turn with its first pages again; smaller dashboards share turns whole. Page counts use the first screen's size, so all screens agree. Each is shown for `-cycle` (default 30s, one Prometheus step at the default resolution) with a thin progress bar along the bottom counting down to the next. The bar is drawn over the last rendered frame, so it does not re-render the dashboard.
- **Sliding:** `-slide N` redraws N times per second with every time axis shifted by the time since the last fetch, so charts drift left continuously instead of jumping on each refresh. Offline views stay frozen.
- **When Anafarg is unreachable:** it keeps the last view with the time axis frozen and shows "Offline since 14:02 · showing data from 14:01".
- **When the link is revoked:** it says "Display link revoked".
- **After a reboot:** it starts from the last frames cached on disk, marked cached.
- **Without a framebuffer:** `-png` renders once to a file; with `-height`, `-page N` picks the page.
- **Network screens:** `-listen :8792` makes the helper a LAN gateway for clients that cannot run the web app. Each connection is one more screen in the same rotation, drawn by the helper at the client's size: `/` is an HTML 4 page that sends its window size and shows MJPEG, or in Internet Explorer a PNG reloaded every 3 s; `/screen.mjpeg`, `/screen.png` and `/screen.mkv` (PNG frames in Matroska for VLC) take `?size=WIDTHxHEIGHT`, `?scale=` and `?name=`. A name keeps a screen's place across reconnects; the page stores one in a cookie and forwards arrow and digit keys to `/key`. `-size` is the default size, and `-output none` runs only network screens.

## Metric explorer

`/explore` is the metric discovery view for chart authors. The pieces:

- **Job list:** every scrape job of a referenced Prometheus. In `rbac` mode a job appears only when the viewer may `get` every PodMonitor, ServiceMonitor, Probe and ScrapeConfig whose scrape pool produces it; jobs never attributed to a monitor stay hidden. Tenant scoping applies on top, as on dashboards.
- **Search:** global over family names, titles, jobs and help text, with ranked subsequence matching (exact, prefix, substring, then fuzzy). Independent Gauge/Counter/Histogram/State/Info filters and known-prefix filters apply across jobs. Matches render as live chart previews, loaded in pages of 24 and queried only near the viewport. Visible charts refresh every 15 seconds; refresh discovery explicitly reloads the catalog.
- **Job page:** its targets, monitors, scrape interval and namespace label. It shows filters for entity labels (node, instance, namespace, pod, container, device…) and a lazily loaded grid of every family's default chart, with the exporter's own metrics before runtime plumbing (`go_`, `process_`). Info and unsupported families are listed with reasons.
- Conflicting global metric metadata is resolved against the exact scrape job. OpenMetrics counter-family metadata is assigned to its `_total` sample when a separate base-name sample exists; it is not applied to that base sample. Genuine disagreements within a job remain unsupported.
- Generated titles strip numeric suffixes, trailing units and underscores; configured chart titles remain authoritative. Raw metric names remain in selectors and detail views.
- The time range stays in the sticky navbar on job, listing and metric detail views. The explorer uses the full desktop viewport below it, with independently scrolling job and metric panes; mobile layouts scroll naturally. The navbar contains no Prometheus link. Listing cards omit query/YAML diagnostics; metric details show expanded YAML and PromQL highlighted by the Prometheus Go lexer. Optional `PROMETHEUS_EXTERNAL_URL` enables browser links for the default Prometheus without changing query transport.
- **Family page:** a large chart with filters on any label, type-aware rendering/statistic selectors, aggregation (op and `by` labels), top-N and stacking. Search and job preview cards expose the same selectors. Alongside it, the `ClusterChart` YAML that reproduces the view, ready to copy into a dashboard.

The API is:

- `GET /api/v1/prometheus`
- `…/{namespace}/{name}/catalog`
- `…/explore?job=&family=&agg=&by=&top=&stack=&var-*=`
- `…/explore/labels?job=&family=`

Every query goes through the same compiler and selector check as dashboards. State-like families without a decoder fall back to raw value lines with a note.

Planned: info-join suggestions and saving a view directly as a ClusterChart for administrators.

## Runtime and operation

One Go service (`cmd/anafarg`) contains:

- dynamic informers for the cluster kinds, a namespace informer and the monitor lister
- discovery per Prometheus, cached for 5 minutes and refreshed in the background while the old catalog keeps serving
- the compiler, engine and renderer
- HTTP and auth

There is no database or broker. Replicas are independent, and session cookies work across them.

The ServiceAccount may:

- create SubjectAccessReviews
- list and watch namespaces
- get, list and watch the Anafarg kinds, including both link kinds
- update link status
- get and list Prometheus resources and monitors

The link key is mounted from a Secret, so the ServiceAccount reads no Secrets.

Its permissions never stand in for a viewer's. The image is `scratch` plus a static binary with embedded tzdata; CA trust is mounted by the cluster.

Planned:

- **Status:** a reconciler writing `Ready`/`ReferencesResolved` conditions to charts and dashboards; links already have status.
- **Metrics:** query latency, cache hits, renders and streams.

Schema validation already happens at admission through the CRD structural schemas and CEL rules, and per chart at render time.

## Driftmower integration

Anafarg runs standalone. Driftmower will deploy it as a dependency and embed its dashboards with page context bound. The mapping of Driftmower's PromQL paths to ClusterCharts, and the removal order, are in [the optional integration plan](docs/integrations/driftmower.md). In short:

- Cluster, node, namespace, Pod and workload resource views become two ClusterDashboards.
- The MCP usage tools later read Anafarg frames, authenticating with a ServiceAccount token, `TokenReview`, and an impersonation review for the caller.
- `query_metrics` and the Prometheus gateway are replaced by Anafarg catalog and chart tools.
- Driftmower's `list pods` gate becomes Anafarg's tenant scope.
- Executive Summary history, Loki log rates, Alertmanager and inventory stay in Driftmower for now.

## Validation

Automated tests cover:

- **Compiler:** tenant matcher injection, including on `where` and `enrich` selectors; `where` before aggregation; variables and external labels; escaping; and parser-level rejection of unscoped, widened, regex-job and joined selectors.
- **Engine:** incremental splicing equal to a full evaluation, late-sample correction, and limits.
- **Rendering inputs:** the layout weights example above, unit formatting, classic heatmap differencing, native histogram decoding/rebinning/merging and stable `colorBy` colors.
- **Auth:** claim mapping.
- **Compiler:** strict link scopes: exact matchers, forbidden families, unknown labels failing closed.
- **Server:** both link kinds and access modes, rotation, "Not shareable", pinned variables, forbidden charts never reaching Prometheus, and the explorer endpoints against a fake Prometheus, checking that every query reaching it carries job scope.

Every bundled and example chart is evaluated against a live Prometheus.

Before production:

- test Firefox 3.5, IE on XP and VLC against `anafarg-fb` network screens on the real devices
- benchmark 12 charts × 50 viewers
- run the authorization matrix against a real API server, including a viewer with partial namespace grants
