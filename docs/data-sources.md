# Query backends and finite archives

`DataSource` (namespaced) and `ClusterDataSource` (cluster scoped) use the same Go envelope and `DataSourceSpec`. CRD generation changes scope and identity, never copies backend or query fields. ChartSpec, DashboardSpec and LinkSpec likewise remain shared specifications. Namespaced Chart/Dashboard resources are still planned; adding the source pair does not invent a second chart implementation.

Charts and dashboards may select a source with:

```yaml
dataSourceRef:
  kind: DataSource
  namespace: team-a
  name: recordings
```

A cluster source uses `kind: ClusterDataSource` and no namespace. `prometheusRef` remains a direct reference to a queryable Prometheus Operator resource. The two selectors are mutually exclusive. A DataSource can use `spec.prometheus.url` for any compatible HTTP API or `spec.prometheus.ref` to resolve an Operator resource. It does not need a fake Prometheus CRD.

## Archive source

An archive source declares the internal Thanos Query URL, the tenant label, a query step floor and a separate authenticated catalog URL. `maxSourceResolution: 0s` preserves native samples. Anafarg retrieves the catalog's type/unit/help and recording bounds instead of requesting live targets/config or evaluating an inventory at the current time.

The supported catalog contract is `anafarg.archive-catalog.v1`: a `datasets` array with `id`, `labels`, `namespace`, `filename`, inclusive Unix-millisecond `start_ms`/`end_ms`, `min_step_ms` and channel descriptors (`metric`, `unit`, `help`, source `labels`, optional scalar `type`: `gauge` or `counter`). Optional dataset `label_names` declares a complete label-name inventory so filters can exclude recordings where a label is absent without guessing. Dataset `labels` are bounded exact-match selectors supplied by the catalog, such as `recording_id` and `revision`. They cannot override the source job or tenant boundary. The source explicitly declares the stored Prometheus `job`; it is not guessed from filenames. Archive numeric channels default to gauges, including numeric state codes. Explicit counters retain counter semantics. Unknown units stay unknown.

Explore lists readable recordings, opens first-to-last samples and keeps UTC timestamps on the query path. Drag selection supports subsecond windows. Finite recordings do not auto-follow the live clock. Query steps coarsen for long windows and respect the configured source floor; a two-Hz source uses 500 ms when zoomed in. Existing live scrape sources retain their 15-second default floor.

Selecting a recording pins **every selector** to the configured tenant label and the dataset’s exact `labels` map. This includes chart joins and derived expressions. A source revision identifies input bytes plus decoding/writing configuration; retrying processing does not create another data revision. `dataset: <catalog-id>` can pin a ChartSpec or DashboardSpec; without it, an archive selects all readable committed recordings. Directories are ordinary Prometheus labels such as `source_directory`; Explore uses its existing label filters, grouping and splits. No directory schema or dedicated selector exists. Archive views automatically span the matching committed entries and omit the live time-range picker. Label filters for catalog-fixed labels also narrow the automatic bounds; chart drag selection remains available for zoom. Multi-recording queries union exact selector tuples before aggregation, so absent catalog entries cannot leak through cross-products of label values. Explicit `range` and `end` still select a smaller historical interval.

The HTTP discovery routes are `/api/v1/sources` and `/api/v1/sources/{kind}/{namespace}/{name}/{catalog,explore,explore/labels}`. Cluster sources use `_` for the namespace path segment. Resource references always use real namespace fields, never this transport placeholder. Canonical source paths include the kind; old Prometheus-only transport routes are removed.

## Credentials and authorization

Catalog bearer credentials are resolved only by the Go service. A namespaced source can reference Secrets in its own namespace; a cluster source must supply the Secret namespace explicitly. The Helm `dataSourceSecrets` array grants the service account `get` on individually named Secrets, without cluster-wide Secret access. No credentials enter browser state, YAML exports or query strings. Endpoint and credential changes replace the registry client rather than retaining stale configuration.

Explore requires `get` on the DataSource/ClusterDataSource and the usual namespace data scope. A namespaced source only discovers archive entries from its own namespace. Catalog filenames and bounds are filtered to namespaces the viewer may read. Missing namespace metadata fails closed. Public dashboard links remain governed by their explicit scopes; pinning an archive never broadens those scopes.

Namespace view/edit/admin bindings aggregate read access to namespaced DataSources. Source management is an installation decision; declaring URLs and credential references is a capability. Keep Query internal and permit only the intended namespace traffic. Permit egress only to the configured query/catalog endpoints, with matching destination ingress policies.

## Removal and cache lifetime

Remove a recording from the authoritative catalog before withdrawing its blocks. Once refreshed, Anafarg rejects its selected dataset ID before consulting cached samples. Store Gateway discovers physically removed blocks on its bucket sync interval; deletion markers additionally obey `--ignore-deletion-marks-delay` (default 24 hours). Restarting the archive pod reloads its bucket view and discards its local emptyDir cache. For an immediate cache reset at the application layer, restart Anafarg as well. This does not itself delete stored data.

Keep block-deletion policy separate from the query service. This change does not add a destructive deletion endpoint, a Compactor or a remote-write receiver.
