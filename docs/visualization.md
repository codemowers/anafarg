# Metric visualization and dashboard specification

Anafarg discovers Prometheus metric families, assigns their data semantics, and renders them as charts without requiring chart authors to write PromQL. Explore lets a viewer filter, aggregate and split those families. Installed dashboards compose the same chart definitions with variables and layouts.

This specification describes the current Go implementation and dependency-free browser UI. Features listed under Planned work are not implemented. Installation guidance for trusted labels and exporters is in [Prometheus multitenancy](prometheus-multitenancy.md); publication rules are in [Sharing dashboards](sharing.md).

## Metric families and type inference

A family is identified by its exact scrape `job` and metric name. Prometheus metadata, recognized component suffixes and documented naming conventions determine its kind. Metadata supplies help and units; unit suffixes supplement missing metadata. Conflicting metadata types produce an unsupported family rather than an arbitrary choice.

Explore's Gauge, Counter, Histogram, State and Info categories describe the inferred visualization semantics. They are not a direct enumeration of the Prometheus wire types: a gauge can be an information table, state timeline, timestamp age or runtime interval.

| Prometheus primitive or convention | Default visualization | Meaning and available alternatives |
| --- | --- | --- |
| Counter metadata or a `_total` name | Rate line | `rate` of each series; cumulative view shows the original counter. Line, stacked area and table renderings are available. |
| Ordinary gauge, `up`, or `scrape_*` metric | Line | Sample values over time, retaining individual label sets unless aggregated. Stacked area and table are alternatives. |
| Classic histogram with `_bucket` components | Heatmap | Per-second observations in noncumulative bucket intervals, pooled across selected sources by default. Bucket lines, stacked buckets, bucket tables, mean and quantile views are available. |
| Histogram metadata without classic buckets | Native histogram heatmap | Native bucket rates, including negative and zero intervals. The same distribution, mean and quantile controls apply. |
| Summary quantile series | Line | Quantiles already computed by the exporter. The `quantile` label identifies separate series; these are not histogram buckets. |
| Summary `_count` | Rate line | Observation throughput, without the observation's unit. |
| Summary `_sum` | Rate or line | Seconds and bytes use a rate; other units remain cumulative sampled lines because observation sums need not be nonnegative. |
| `_info`, `_labels`, or `_annotations` | Information table | Label values are the content; there is no implicit numeric trend. |
| Known one-hot state family or a recognized state-like name | State timeline | Active state labels form entity lanes. A documented numeric state decoder can also define states. Raw line and area views remain available. |
| Other `*_time_seconds` gauge or a recognized family `_created` component | Age line | At each scrape, sample timestamp minus the timestamp value. Latest-value views format the timestamp relative to now. |
| `*_boot_time_seconds` or `*_start_time_seconds` | Runtime intervals | Horizontal lifetime blocks, with process starts and Pod incarnations where ownership metadata is available. Line and area overrides show ages. |
| `ALERTS` | State timeline | Pending and firing intervals, preserving gaps between alert occurrences. |
| `ALERTS_FOR_STATE` | Active-duration intervals | Activation timestamps define alert intervals and elapsed active duration. Line and area overrides show age. |
| Untyped family with a trusted unit or narrow seconds, bytes or ratio naming convention | Line | A sampled value; no counter semantics are invented. A display suffix alone is not sufficient for every untyped family. |
| Unrecognized or conflicting semantics | Unsupported | The catalog exposes the reason. Selecting a renderer does not supply a missing type or state decoder. |

Classic histogram components fold into the base family. Summary quantiles, summary components and family creation timestamps retain their separate meanings. Recognized exporter-specific conversions, such as documented storage data-unit scaling, happen before display; arbitrary numeric enum meanings are not inferred.

Implementation: [family inference](../internal/catalog/infer.go), [query compilation](../internal/compile/compile.go), [frame construction](../internal/panel/build.go).

## Queries and units

Counter and histogram rates use a window at least four scrape intervals, at least one minute, and at least the query step. Authorization and chart filters apply before aggregation. Refreshes use step-aligned incremental range queries; top selection and enrichment periodically recompute fully. Authorization runs before cache reuse.

Units belong to source values. Rates normally append `/s`; rates of `_seconds_total` without an explicit unit override display as utilization percentages. Ratios display as percentages, bytes use binary prefixes, and ordinary numbers use three significant digits with decimal large-number prefixes. Durations use adjacent human units and timestamps show age. The Go and browser formatters follow the same rules.

An epoch-age line uses `timestamp(metric) - metric`, so repeated query evaluations between scrapes do not add artificial age. A latest timestamp is instead formatted against the current time.

Implementation: [compiler](../internal/compile/compile.go), [Go units](../internal/units/units.go), [browser units](../ui/embed.js).

Horizontal time axes default to clock timestamps. `timeAxis: relative` renders
elapsed labels relative to the selected window's end, such as “2h ago”; hover
continues to show exact timestamps. Explore exposes this as **Time labels** and
preserves it in its URL and YAML export.

## Gauge value durations

An ordinary gauge, or an untyped scalar with an explicit value mapping, can use `render: duration` with `duration.values`, a list of exact numeric `value`, human-readable `label` and optional `color` mappings. Each mapped value renders contiguous observed intervals with elapsed-duration labels, using the shared state-interval renderer. Unmapped, missing and nonfinite samples break intervals; no interval bridges a missing query step. Durations start at the first matching sample in the selected window, rather than claiming the underlying condition started then. Multiple mappings show transitions in one entity lane; a single mapping isolates one value. This does not change gauge inference, ingestion or PromQL, and does not apply to counters, histograms or timestamp ages.

The bundled target history maps `up = 1` to green **Up** intervals and `up = 0` to red **Down** intervals, with currently down targets first. It keeps all returned target lanes rather than selecting the twelve highest values. Explore offers **Value durations** and comma-separated **Match values**, preserved in its URL and YAML export. Chart details may stack numeric series by `job`, including sources spanning all jobs; job stays an exact authorization boundary on each query leaf.

## Histogram distributions and statistics

### Distribution rendering

The horizontal axis is time. Each vertical band represents a bucket interval, labeled with its actual boundaries in the observation unit. Bands have equal display height; their physical height does not imply equal numeric bucket width. Color represents observation rate, with square-root scaling relative to the heatmap maximum. Missing values are not observations.

Classic bucket rates are cumulative. Adjacent bucket rates are subtracted to form interval rates; the `+Inf` bucket retains overflow. Nonmonotonic differences are clamped to zero and reported as warnings. Multiple sources are summed into a single distribution unless query grouping or Explore splitting separates them; remaining groups reaching one heatmap are pooled with a warning.

Native histograms retain their supplied intervals when those intervals do not overlap. Overlapping layouts are rebinned by logarithmic width, or linear width for intervals touching zero, with an approximation warning. Adjacent display rows merge until at most 48 remain, preserving summed observation counts. Explore reports this display reduction.

Line and stacked-area overrides display these interval rates, not the original cumulative `_bucket` values. The table override shows the latest values of the resulting bucket lines.

### Mean and quantiles

Mean and quantile views return scalar time series with the observation unit. For classic histograms, mean is the rate of `_sum` divided by the rate of `_count`; quantiles use `histogram_quantile` over bucket rates. Native histograms use the corresponding histogram sum, count and quantile functions.

Grouping pools observations before computing the statistic. Histogram statistics accept `sum` aggregation with retained labels; they reject other aggregation operators and a second `then` aggregation. Without an explicit aggregation, statistical views retain source series. Averaging already computed per-source quantiles is not the pooled quantile operation.

Explore offers the mean and p50, p90, p95 and p99; a valid custom quantile in the URL is also retained. Summary quantiles remain exporter-provided gauge-like lines and cannot be converted into a pooled histogram distribution.

Implementation: [histogram compilation](../internal/compile/compile.go), [classic buckets](../internal/panel/classic.go), [native buckets](../internal/panel/native.go), [heatmap drawing](../internal/render/heatmap.go), [rendering overrides](../internal/panel/rendering.go).

## States and timestamp intervals

A one-hot state family identifies the state with a label such as `phase`, `state`, `status`, `condition` or `reason`. Samples equal to one activate that state. Entity identity excludes the state label and redundant scrape transport labels. No active state becomes `none`; simultaneous different active states become `conflict`.

Known numeric decoders map documented values to names and colors. Unknown values in such a decoder remain visibly unknown. A state-like family without a state label or decoder falls back to raw numeric lines with a warning. Names alone do not establish numeric enum meanings.

One-hot deduplication uses `max by` the entity labels while retaining the state label. Summing or averaging state codes does not define an entity state. State timelines share a time grid; consecutive observations of the same state can merge subject to gap rules. Missing alert observations do not bridge separate alert occurrences.

Runtime intervals use boot or process-start timestamps. Historical Kubernetes Pod information and creation metrics identify Pod incarnations; StatefulSets group by ordinal, DaemonSets by node, and Deployments by ReplicaSet owner. Sequential incarnations reuse lanes and process restarts split intervals. Missing ownership information leaves Pod or node identity visible rather than guessing a controller.

Activation and runtime blocks retain the real start time even before the visible window. Age-line overrides are necessary before aggregating timestamp ages; aggregating runtime timestamp intervals directly is rejected.

Implementation: [states](../internal/panel/states.go), [timestamp intervals](../internal/panel/runtime.go), [ownership queries](../internal/server/runtime.go).

## Explore controls

Explore selects a Prometheus resource, job and family. Search spans names, titles, jobs and help; type and prefix filters narrow the catalog. Previews load in batches of 24 and query near the viewport. Visible charts refresh every 15 seconds; discovery refresh is explicit.

| Control group | Control | Effect |
| --- | --- | --- |
| Filters | Label and values | Adds matchers to the source query. Multiple selected values for a label are alternatives; different labels apply together. Removing a chip removes that selected value. |
| Data | Counter | Chooses rate per second or cumulative counter values. |
| Data | Histogram statistic | Chooses distribution, mean or a quantile. |
| Data | Aggregate | Numeric series offer separate series, average, minimum, maximum, sum or count. Histogram distributions offer pooled observations or sum by retained labels. States offer separate entities or deduplication. Info metrics have no Data controls. |
| Data | Keep labels | Retains chosen labels in aggregation results. Without retained labels, an explicit aggregate combines all matching series. |
| Data | Top series | Bounds numeric line series by latest magnitude. The UI accepts 1–100; eligible families are gauges, counters and histogram statistics. |
| Display | Render | Selects a supported drawing mode without changing the metric's declared semantics. |
| Display | Split charts | Evaluates one chart per discovered value of a series label, before aggregation or histogram pooling. |
| Display | Stack series | For gauges and counters, sum by the chosen label and draw stacked areas; the URL retains the equivalent aggregation and render settings. |

Rate and scalar charts have a default display limit of 12 lines even without an explicit Top selection. Ranking selects whole series for the frame rather than independently changing membership at every timestamp. Declarative `top` can include an `Others` series and minimum-share filtering; the Explore Top input sets the count. Latest-value tables default to 50 rows. Limits are reported in the frame.

### Labels available for breakdown

The split picker and aggregation-label picker offer labels with more than one discovered value and no active filter on that label. Adding any filter on a label clears that label from the UI split and retained-label choices, even when several filter values are selected. The API can still intersect an explicitly supplied split with selected values. The API rejects splitting on `job`, `__name__`, `le`, or more than one label at once. Histogram bucket boundaries therefore cannot be mistaken for independent source entities.

Split values are discovered for the selected time range, existing filters and viewer scope, intersected with any selected values, then naturally sorted. Each child chart receives a single exact split-label value alongside the other filters. The server evaluates at most 24 groups per request, with at most four evaluations in parallel. It reports the number of additional groups and asks the viewer to narrow filters. No matching split values produce an explanatory input message.

For example, splitting an application request histogram by `instance` yields one distribution per endpoint. Splitting by `method` and choosing a p95 view with sum aggregation pools the selected instances within each method before computing that method's p95. Keeping `instance` as well yields separate endpoint statistic lines within each method chart.

Filters, aggregation, retained labels, rendering, statistic, Top, split label and time range are recorded in the Explore URL. Browser navigation restores those choices. Switching to another family resets family-specific settings unless explicitly supplied.

Implementation: [Explore UI](../ui/explore.js), [Explore query and splitting API](../internal/server/explore.go), [line selection](../internal/panel/lines.go), [table construction](../internal/panel/table.go).

## Render capabilities

| Rendering | Eligible data | Result |
| --- | --- | --- |
| Auto | Supported families | Uses the inferred default. |
| Line | Gauge, rate, state, histogram | Numeric histories, raw state samples, or histogram interval rates. Timestamp intervals become age lines. |
| Stacked area | Gauge, rate, state, histogram | Stacks the numeric histories, including histogram interval rates. |
| Table | All supported families | Info labels, latest numeric values, latest histogram bucket rates, or state and runtime details. |
| Heatmap | Histogram distribution | Requires histogram buckets, not a mean or quantile result. |
| State timeline | State family | Requires a state decoder or suitable state labels; undecodable state-like samples fall back to raw lines. |
| Runtime epochs | Timestamp family | Runtime or activation intervals. |
| Gauge | Declarative meters | Capacity gauges; not an automatic renderer for an arbitrary gauge metric in Explore. |

Choosing Table for a range chart changes presentation to its latest values. Declarative `view: latest` instead requests an instant query. Info families use instant queries automatically. These are different operations.

Capabilities come from [Go schema metadata](../internal/api/v1alpha1/schema.go), used to generate [browser capability metadata](../ui/chart-schema.js); the compiler validates combinations independently of the UI.

## Chart definitions and series meaning

Implemented resources are administrator-installed, cluster-scoped `ClusterChart` and `ClusterDashboard` in `anafarg.codemowers.io/v1alpha1`. Chart definitions reference a Prometheus Operator `Prometheus` with `prometheusRef: {namespace, name}`; there is no DataSource kind and `PrometheusAgent` is not queryable. Discovery obtains endpoints, TLS, route prefix and external labels from the Prometheus resource.

A chart has one source form: `metric`, `series`, `combine`, or `meters`. Typed refinements express matches, aggregation and a second aggregation, Top, combinations, series overlays, information-metric filters, enrichment, view, stacking, legend and colors. Every compiled expression is parsed by the Prometheus PromQL parser; every selector must have an exact job matcher before execution. Label corrections belong in scrape-monitor relabeling, not query-time relabel rules.

`where` filters source entities through matching information-metric keys before aggregation. `enrich` performs a backend left join for labels, preserving source values and series. Ambiguous join payloads remain unenriched and report coverage. Sum and difference combine 2–8 operands; a ratio combines two. Query-time label filters and authorization apply to auxiliary selectors as well as the main metric.

Series semantics are explicit:

| Role | Default visual meaning |
| --- | --- |
| `usage` | Filled usage, in the base stack layer. |
| `cache` | Filled cache or buffers, above usage. |
| `request`, `limit`, `capacity` | Reference values, with semantic colors and default dashed styling. |
| `read`, `receive` | Positive direction, cold palette. |
| `write`, `transmit` | Mirrored direction, warm palette; formatted values preserve their positive magnitude. |

Fill, dashed lines and colors are visual overrides. Resource identity and reference behavior must not be inferred from names, internal keys or stroke style. `referenceView` selects overlay, strip or adaptive presentation; the adaptive reference reveal threshold defaults to 0.7 and can be overridden with `referenceRevealAt`.

Meters explicitly pair used or free values with capacity per entity. They render as capacity bars in tables or as gauges, with missing, zero and unlimited capacities distinguished. Meter definitions and semantic reference series are authoring features, not inferred pairings offered for every explored family.

Implementation: [resource types](../internal/api/v1alpha1/types.go), [compiler](../internal/compile/compile.go), [series roles](../internal/presentation/role.go), [meters](../internal/panel/meters.go), [reference views](../internal/render/usage.go).

## Dashboards and detail breakdowns

Dashboards compose referenced or inline charts in stacks, rows, repeats and catalog views. Every chart and repeated group uses a shared 24em readability minimum, relative to the browser's inherited font size. Rows wrap before panels become narrower than that minimum; screens narrower than a single panel still show it at the available width. Manifests have no width setting. Row weights divide extra space. Raster and framebuffer layouts use the same rule at the default 14px UI font size. Variables bind context and label selections to those charts. A missing required scrape job marks a dashboard unavailable in the listing while keeping it visible; optional overlay sources do not determine availability. A chart whose series are all `optional` is hidden when none of them is discovered, and a heading whose section becomes empty is hidden with it; unknown discovery never hides a chart. A chart with a required source keeps showing its missing-metric error. Discovery failures remain unknown availability rather than claims of missing exporters.

Explore and chart detail views can split a source before aggregation or histogram pooling. Detail views discover labels from the primary source with its matches, information filters and viewer scope preserved. Explicit source splits query up to 24 groups with four evaluations in parallel. Numeric details also offer stack-by-label; this retains the selected grouping label and draws stacked areas without modifying the installed chart. Automatic detail grouping and enriched/output-only labels still group entities retained in the evaluated frame. They cannot recover series removed by Top selection.

Detail grouping can be automatic, combined, or selected explicitly using up to three labels. A chart's `details.splitBy` overrides automatic choices; an empty list keeps the combined view. State timelines default to a shared view. Meters already separate entity rows; multi-column meter tables may suggest grouping by node or namespace. Other charts prefer stable resource identities over scrape transport labels, with meaningful companion labels for opaque identities. Details render at most 100 groups and report the remainder.

Context variables from an embedding host use the same bindings as dashboard variables. The planned optional integration accepts cluster, region, namespace, node, Pod and workload context; see [Driftmower integration](integrations/driftmower.md).

Implementation: [dashboard evaluation](../internal/server/eval.go), [availability](../internal/server/dashboard_availability.go), [detail grouping](../internal/server/details.go), [label policy](../internal/labelpolicy/policy.go).

## Alerts

The bundled Alerts dashboard aggregates state timelines by `alertname` within each severity; firing takes precedence over pending when instances are in both states. Active-duration bars use the earliest active timestamp per alert name. The browser adds a current rule inventory below the overview, grouped by alert name and including inactive rules from Prometheus's `/api/v1/rules`. Below the dashboard, the browser lists alert names in Explore's plain list style: firing, then pending, with inactive names folded. Each row shows the name, firing and pending instance counts, the longest active duration, severity, the summary annotation with template placeholders elided, and missing inputs or evaluation errors. Critical names come first within each state. Search matches names, summaries, severities and active-instance label values; state and check filters narrow the list. Search and filters persist in the URL. Namespace-scoped viewers, who are refused the inventory, see no inventory section. Selecting a name opens an alert page in Explore's layout: a sidebar with the same search and filters and every alert name grouped by state, and a main view with the name, state and severities, summary and description, the rule and its input samples, and finally the active instances. Sidebar navigation keeps the sidebar and records history. The rule (expression, group, pending period, evaluation health, labels and annotations) and input samples are always expanded; the input heading carries an exclamation badge when any input has no samples. Instances are shown as one active-duration chart broken down by instance labels for the selected time range, not as a table. Named input metrics link to Explore using the same Prometheus and exact job when present; without a job they open Explore's search with exact metric-name matching, where a raw series name such as `x_bucket`, `x_sum`, `x_count` or `x_total` also matches family `x`. The page omits the configuration file path. Definitions with the same name retain their file and group identities.

Input checks parse the loaded PromQL and check each distinct selector with its exact matchers, range window, offset and timestamp modifiers. Missing samples are marked with an exclamation mark; query failures, partial responses and unfinished checks are unknown. Selectors within `absent` or `absent_over_time` intentionally test absence and do not produce missing-input warnings. Checks establish sample availability, not correctness of joins, sufficient samples for rates, expected entity coverage, or the alert condition. Inputs inside subqueries are reported as unknown rather than checked outside their time context. Recording-rule outputs are checked as selectors; their dependencies are not recursively audited. Current rule state and input checks refresh once per minute while the page is visible, independently of dashboard time and variable filters. Work is bounded to 256 distinct checks and 20 seconds per request; detail requests check only the selected alert name.

Rule inventory and arbitrary evaluator selectors require dashboard access and cluster-wide data access. Namespace-scoped viewers retain the existing tenant-filtered charts; rule inventory is unavailable to them and to public display links. No rules or Alertmanager configuration are changed.

Implementation: [rule inventory and input checks](../internal/server/alerts.go), [alert pages](../ui/alerts.js).

## Empty windows and failures

An empty chart stays expanded with **No samples for this window**. Without any chart-spec setting, the server looks for an earlier finite chart-query result and, when found, shows **Last sample:** with its absolute timestamp and age. It does not render older samples or change the selected window. Zero values are data.

The lookup covers 24h before the selected end time, capped by installation MaxRange. A sparse query uses about 288 evaluation times, followed by a 15-second refinement near the newest result found. Brief activity between sparse steps may be missed. An unsuccessful lookup reports that no earlier samples were found within its bound, not that no data ever existed. All-jobs charts show the empty-window message without this lookup.

Lookups preserve chart matches, selected labels, exact jobs and namespace scope. Retained-family discovery is request-local. The lookup has a 20-second deadline, normal engine limits and at most 50,000 returned samples per query. Offset and `@` selectors and experimental PromQL features are not used. Errors, permission denials, stale results and partial-response warnings never become absence claims.

Implementation: [last sample lookup](../internal/server/historical.go), [empty-state rendering](../internal/render/chart.go), [empty-state tests](../internal/render/historical_test.go).

## Presentation conventions

Legend labels are selected automatically: use a unique `name`, then a unique `hostname`; show `instance` only when friendlier labels and resource dimensions cannot distinguish the series, and only when it resolves that ambiguity. `legend: [name, hostname, instance]` supplies ordered label hints; entries are plain label names, without expression or composition syntax. Resource dimensions such as node and device remain available when no friendly identity identifies a series. Raw labels, source identity, selectors and exporter links remain intact. A chart aggregated `by` labels always names its group in the legend, even with a single series or when every series shares that group, unless a detail subsection heading already names it.


Dashboard plot clicks add shared time markers to every time-dimensional panel. Up to five markers remain, each with a consistent color across the dashboard; adding a sixth removes the oldest. Clicking within eight screen pixels of an existing marker removes it instead of adding another. Escape or the navbar’s clear button removes all markers. Markers survive refreshes and resize with the plots; dragging still selects a time interval and enters vertical triage.

Dashboard chart titles, legends, overflow counts and the detail link open an expanded panel using the same dashboard-authorized endpoint and selected range/end/variables. Plot clicks retain time-marker behavior. Detail views expand the chart layout to show compactly omitted entities, with a filter above the charts; configured query limits remain visible. They do not append a duplicate data table. Standalone charts use the same detail layout. The cluster resource dashboard includes MinIO bucket bytes with `max by (bucket)` aggregation to deduplicate replicated reports before stacking.

Chart details automatically split enriched time series using stable resource identities (disk model + serial, then bucket, node, pod and other meaningful dimensions); the split selector offers every surviving label, a combined view and the inferred default. The chosen split and the filter above the charts are shareable URL state. Filters and splits only narrow an already authorized normalized frame. Details do not repeat the rendered values as a trailing HTML table; multi-column meter views split by a parent node or namespace, while single-column gauges remain together for comparison. Detail groups use subsection headings and hide the dashboard instant bars.

The `read`/`receive` and `write`/`transmit` roles assign stable cold and warm entity shades. The cluster network and disk throughput/IOPS views use cold reads/receive and warm writes/transmit, stacked history above zero and mirrored below. `snapshot: {by: [node]}` adds proportional mirrored bars below the history from the latest finite rate samples at the same chart step; both directions and all nodes use a common zero-based magnitude scale, with values labelled in bytes/s or IOPS. Missing/stale samples never become cumulative-counter values. Runtime blocks use bright green/yellow/orange/red backgrounds and contrasting duration labels. Heatmaps paint only cells with positive observations; zero or absent cells have no background tint, and classic bucket differences require both adjacent cumulative bucket samples.

Directional dashboard history pools the entity series into one summed receive/read history and one summed transmit/write history. Raw entity lines remain available for per-node snapshots and configurable detail splits. Snapshot rows put the node and both latest rates on one baseline, with cold read/receive bars to the left and warm write/transmit bars to the right, using the same scale. There is no horizontal divider between history and snapshot. Details show labelled subsections without instant bars or trailing tables.

When a Prometheus external URL is configured for the chart source, chart details offer links opening the compiled, authorized queries and enrichment query in a new Prometheus tab, carrying the chart range and end.

All state and runtime bars use shared compact duration labels when the visible block has enough room: state duration starts at the observed phase transition, while runtime duration starts at its boot/process timestamp. Stacks order series by absolute variation per elapsed time, putting the steadiest layers nearest zero on each mirrored side without changing values or assigned colors. Series may declare `fill: true` to shade usage down to zero while reference requests/limits remain overlaid lines; CPU/memory/PV resource views use blue usage, green requests and red limits. CPU throttling stacks the nonzero container ratios and leaves the summed axis unconstrained by 100%.

Node/cluster memory composition uses node-exporter: non-cache usage is `MemTotal - MemFree - Cached - Buffers - SReclaimable`; the yellow cache/buffers layer sums `Cached + Buffers + SReclaimable`. Thus the filled total is `MemTotal - MemFree`, with no overlap. The `cache` role puts its layer above usage before the within-layer variability ordering. Gray reference lines indicate hardware CPU/RAM capacity. Stacked per-node views sum reference values across the displayed nodes; details rebuild references within each group. Sum/difference combines accept 2–8 operands, while ratios remain binary.

The memory-by-node comparison stacks only the summed container working sets for each node (`container_memory_working_set_bytes`, excluding empty/POD containers), without a second cache layer. Host cache composition remains on the cluster memory summary. CPU and memory summaries overlay explicit red Pod resource-limit totals, with Running/Pending filtering, alongside green requests and gray hardware capacity.

CPU/memory resource charts declare `referenceView: adaptive` and declare request/limit/capacity roles for reference series. Their main scale follows actual usage (including displayed cache). A reference line appears in history once the usage peak reaches 70% of that reference's maximum over the selected range; otherwise it cannot expand the usage axis. Current reference values and usage percentages remain visible on a compact reference rail. `strip` always keeps references off the plot, while `overlay` retains the original scaling. Legends omit shared label values, including configured legend labels and identities already named by a detail subsection; full labels remain available for tooltips and grouping.

Legend compaction also removes common role tokens across the usage series (for example, repeated `used` or `working set` prefixes), while preserving differing roles such as read/write and used/cache.

Automatic series naming hides IP scrape addresses behind stable pod/node identities even when addresses change across restarts, provided the exporter port stays the same for that entity. Endpoint/service/replica and rollout-hash labels are presentation plumbing; low-level container/UID/image labels are hidden when a pod identity exists. Explicit YAML legend/column choices can still select raw labels. One-hot state timelines key rows by stable resource identity rather than hidden scrape plumbing, stitching restart histories while preserving namespace, pod and domain labels. Equal overlapping states coalesce; disagreeing states remain a conflict. The newest raw labels stay available on the row for inspection. Numeric time series are not merged by presentation filtering.

The synthetic Others series has its own detail subsection named `Others` when splitting by a resource label; its lack of a single pod/node label is not reported as an unavailable resource.

State labels have built-in semantic colors without chart YAML: idle/unknown/none are gray; success/succeeded/completed and healthy states green; failed/error and unhealthy states red; pending/starting/throttled yellow/orange; scraping/processing/syncing blue. Matching ignores case, spaces, underscores and hyphens. Explicit chart colors override defaults; unrecognized labels keep stable hashed colors. Chart and explorer detail controls stay in one horizontally scrollable row. Dashboard/chart and explorer/job/metric breadcrumbs live in the top navbar.

Time markers are stored in browser localStorage, scoped by Anafarg origin, with up to five timestamp/color pairs. Dashboards, chart details, explorer listings/details and other open tabs share updates; reloads and navigation preserve markers. Clicking a marker removes it, and the clear control or Escape on a chart removes all. Storage-disabled browsers retain markers in memory for the current page.

State-chart details default to one shared grid containing all entity rows on the same time axis, rather than automatically making a separate chart per pod or registry. Explicit label splitting remains available.

State-chart details can filter rows by an entity label/value, by any state observed in the selected range, or by latest state. Filtering preserves the chosen rows' full history on the shared grid. Filter choices are shareable URL state and operate only on already authorized frames.

The navbar offers local time or UTC for all chart views. The browser stores the mode in localStorage and sends its IANA timezone (or UTC) with render requests. Axes, tooltip timestamps, runtime timestamps and selected dashboard intervals follow the same choice, while elapsed durations and stored marker instants remain unchanged. Changing the mode refreshes visible charts and synchronizes the preference across tabs.

Roles are the only semantic series classification. Reference membership, direction, cache layer and default styling are resolved from roles; dashed/fill/color are independent visual overrides. Sources and synthetic Others series carry explicit identifiers, never inferred by splitting display names or keys. Frames own normalized label maps and expose shared raw samples plus lightweight display/group references. Identity and display label policies are separate. Structural CRDs and browser capabilities are generated from Go definitions. Git manifests must be adapted to the current schema; no backward compatibility or automatic migration is provided.

## Access and output consistency

Authentication modes are `rbac` by default, `oidc` for verified users with unrestricted read access, and `anonymous` for unrestricted reads without login. Failed verification never falls back to anonymous. Browsers use a backend Authorization Code and PKCE session with issuer, audience, nonce and signature verification. Tokens remain backend-side in encrypted Secure HttpOnly cookie sessions. Session keys derive from configured client-secret material unless separately configured; rotation invalidates derived sessions. Bearer embedding requires a verified access token for Anafarg's audience. OIDC is provider-agnostic; Helm enables the optional Passmower provisioning integration by default.

In `rbac` mode, reading an installed chart or dashboard requires `get` on that resource. The shipped viewer ClusterRole grants chart and dashboard `get` to `system:authenticated`; it does not grant namespace data access. Namespace-scoped series additionally require `list pods` for their namespace; unlabeled node and cluster series are shared with authorized dashboard viewers. The default tenant label is `namespace`, or the Prometheus resource's enforced namespace label. Label integrity is established by ingestion and admission, as described in [Prometheus multitenancy](prometheus-multitenancy.md).

Explore additionally requires `get` on every monitor associated with the job. An unknown job and an unreadable job are indistinguishable to its caller. Splits and label lookups use the same access boundary as combined charts.

Dashboards remain private until published by a `ClusterDashboardLink` or `DashboardLink`. Cluster links can publish all data or specified namespaces. Namespace administrators can publish only dashboards that opt into namespaced sharing, and only their own namespace's series. Namespace-bounded links reject charts with unscoped families and never query them. Link routes expose dashboards, not individual charts. See [Sharing dashboards](sharing.md) for link tokens, routes, rotation and access scopes.

One Go scene, layout and renderer produces browser SVG and the display list rasterized in pure Go by the `anafarg-fb` wall helper. Rendering overrides, interval semantics and empty messages are shared across outputs. The helper binds variables with `--var` and retains its last view with a stale marker when offline. The helper serves older browsers and media players through its LAN listener; the application server has one modern HTTP listener.

## Exporter links and query diagnostics

Visible instance values in chart tables, legends, interval lanes, tooltips and selected Explore filters link to their exporter in a new tab. Authorized query results determine which instances enter each frame. Discovered scrape URLs supply the scheme and metrics path; plain instances use an HTTP URL when target metadata is unavailable. Only HTTP(S) links without embedded credentials are accepted. Raster outputs retain the same text and layout without hyperlinks.

Failed primary chart queries and enrichment queries emit a structured `Prometheus query failed` warning with chart ID, Prometheus reference, expression, query type, requested start/end and error. Cancellation caused by another failed query is suppressed. Browser errors and stale-data fallback behavior remain the same.

## YAML export and maintained resources

Explore exports a combined view as a `ClusterChart`. A split view exports a `ClusterDashboard` with a repeat bound to the split label and an inline chart. Filters, metric identity, statistic, render mode, aggregation and Top choices become typed fields; selected split-label values become dashboard variable choices. Export provides YAML to install; it does not save resources directly from the browser. The Source tab in a dashboard panel opens that selected chart definition, including inline or repeated panels, while the dashboard Source tab still opens the full dashboard. Panel source resolution does not evaluate chart data, and is restricted to dashboard-authorized API routes.

`chart/files/` contains automatically provisioned general-purpose Kubernetes resource, alert and monitoring-target dashboards. The Monitoring targets dashboard uses `up` across all discovered jobs for responding percentages, responding versus discovered counts, and per-target 0/1 history; scrape duration and sample counts provide diagnostics. It preserves missing-sample gaps and offers namespace, node, pod and instance filters plus per-instance chart details. Exporter dashboards (CloudNativePG, Dragonfly, llama.cpp, MikroTik, MinIO, OpenWrt, SMART/NVMe, Traefik) sit beside them as `chart/files/<name>/`. `provision.dashboards` lists the bundles Helm installs, all by default; the files are plain YAML and can also be applied without Helm. Changing the public bundle is separate from removing an installation's independently managed dashboards.

## Planned work

Namespaced Chart and Dashboard kinds and tenant-run Prometheus integration are planned. Routes and authorization remain shaped to accommodate them, but only the cluster chart/dashboard kinds described above are implemented. Information-metric join suggestions and direct administrator saving from Explore remain planned; typed declarative enrichment is already implemented.


A chart without a `title` is named from its metric's HELP when that reads as a
name: leading `[ALPHA]`-style tags and deprecation notes, counting openings
("Number of", "Total number of", "The") and units ("in seconds", "(in bytes)")
are removed, and the first sentence is kept. A sentence ends at `.`, `!` or `?`
followed by a space and a capital or parenthesis, or at `; `; a period without
a following space (`runtime.AddCleanup`, `1.34.0`) or after `e.g.`, `i.e.`,
`etc.` or `vs.` does not end it. The name-based title is used instead when the
result exceeds 56 characters, contains an underscore, restates a procfs or
netstat field, or is shared by different families of the same source.

Metric help appears immediately beneath the title, limited to one ellipsized line
on compact charts; under a HELP-derived title it shows the rest of the HELP, or
the metric name when nothing remains. Chart details show the complete description (falling back to
Prometheus HELP) and list all distinct authorized PromQL expressions beneath the
chart, including info joins and explicit split queries. Query text remains
available on upstream query failures. With a configured external Prometheus URL,
each expression opens its own query in a new tab with the chart range and end
time; without it, expressions remain plain monospace text. Explore exposes its
expressions directly in the metric detail view.

Charts may declare `bands: [{min: -80, max: -67, color: "#e8c33d", label: Okay}]`.
Bounds are finite, ordered, non-overlapping intervals; lower bounds are inclusive
and upper bounds exclusive. Either bound may be omitted for an open interval.
Bands color a narrow strip beside the value axis on line charts and heatmaps.
Heatmaps use a blue observation-rate scale with white for empty or missing cells;
value bands never tint the plot background or the cells. RSSI metrics in dBm default to Weak below
−80, Fair from −80 to −67 and Good above −67 in both Explore and dashboards;
explicit chart bands override those defaults. Other dBm measurements do not
imply signal quality. Classic histogram
buckets with nonpositive first boundaries start at negative infinity, with smaller
values below larger ones. Repeated chart headings use the existing chart info
join and the same unique-name preference; IDs and bindings retain raw label values. Multi-instance histogram details default to one chart
per instance, with explicit split controls.

Info enrichment may use one `info` metric or `sources: [{job: clocks, name: clock_info}, {job: clocks, name: firmware_slot_info}]`, with shared `keys` and `labels`. Each source is scoped before querying. Complementary nonempty labels merge by key; conflicting values leave that key unenriched with a warning. A missing secondary payload never removes the primary series.

## Finite recordings

Archive DataSources discover metrics and recording bounds from an authenticated catalog. Explore selects an immutable import revision and opens first-to-last samples; it does not pretend old samples exist at the current time. Native 500 ms samples can be queried when zoomed in. Longer views still coarsen to bound points. Finite datasets stop automatic live polling. See [source contracts](data-sources.md) for tenant enforcement and the shared namespaced/cluster spec.

## Geographic coordinate charts

A Chart CRD declares the combined coordinate source; maps are never a rendering mode for an individual metric in Explore. A chart can declare a `geo` source instead of metric/series/combine/meters. It supplies explicit latitude and longitude FamilyRefs (degrees), optional altitude (metres), optional `by` entity labels, a `colorBy` label and a `maxGap`. `render: map` starts in 2D; `render: map3d` requires altitude and starts in 3D. The browser offers 2D/3D, Fit and labeled color legends. Click a position to add a synchronized time marker.

Every axis goes through the usual typed compiler and namespace and dataset-selector checks. Pairing is by entity and equal query timestamp; ambiguous joins fail. Invalid coordinates, missing altitude in 3D, missing fixes, large time gaps and dateline jumps break tracks. Namespace, source-declared dataset labels and the color label remain join keys even when `by` narrows other identity labels. Values are not inferred across missing fixes.

The interactive component bundles MapLibre; `ui/map/SOURCE.json` records asset hashes and the pinned license/version. This is the explicit geographic-map exception to the otherwise dependency-free browser UI. The SVG/raster path renders a projected track (isometric with altitude for 3D) without fetching map tiles, retaining offline exports and framebuffer use. Stages are ordinary series labels; coordinate charts do not depend on a particular application.

The burger menu offers Bright and Dark appearance. The browser stores an explicit choice in localStorage and applies it before the first paint. Without a saved choice, appearance follows the system preference. Changes update UI colors and chart rendering, including across open tabs. UTC/local time is stored independently in the same browser.

### Label syntax in browser details

A chart can declare `labelSyntax: {query: sql}` to highlight SQL label values
in split-chart headings in the browser. The same field works on inline charts.
Without an explicit syntax, browser details detect SQL statement prefixes and
leading comments (including `/* pgwatch generate */`); query/sql/statement label
names supply additional hints. Ordinary prose remains plain. The browser
preserves original text, wraps long lines and inserts token text safely. Full
label text is available beneath combined and split charts, with Copy controls.
SVG and native raster/framebuffer output share whitespace-compacted previews,
SQL detection, JetBrains Mono measurement and pixel-width truncation. Truncated
code includes a stable short identifier to distinguish similar prefixes. Legend
label text is capped at 160 pixels during both row layout and painting, reserving
space for numeric values and the overflow indicator. Raw
labels, grouping keys and selectors are never shortened.
`top.at` defaults to `end`; omit it when exporting that default.

Metric and series references may omit `job`: discovery resolves the named
family across jobs and the compiler still emits exact job matchers, including in
`where` and `enrich` joins that inherit it. Omission is the only way to select
every job; `job: "*"` is rejected. Set `job: ""` explicitly for jobless
recording-rule series, or name a job to restrict discovery. This applies to
inline charts too.

Required dashboard selectors automatically select the first sorted available value when no nonempty default, URL selection or embedder binding is supplied. Optional selectors retain All. Empty or failed discovery is shown explicitly rather than offering a Choose placeholder or inventing a value.

Explore filter controls select the first available label and unused value. Add filter applies the selection; merely opening Explore does not add a filter. Controls with no available choices are disabled.
