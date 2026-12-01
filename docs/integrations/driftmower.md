# Driftmower resource views in Anafarg

Anafarg's general-purpose [resource dashboards](../../chart/files/resources)
are useful standalone and can also replace Driftmower's Prometheus-backed
resource views. Helm installs them with `provision.dashboards: true`.
This optional integration plan describes embedding them in Driftmower and
removing its duplicate PromQL. The dashboards belong to Anafarg independently
of this integration; Driftmower is not changed here.

## Mapping

| Driftmower (driftmower repo) | PromQL today | Anafarg replacement |
| --- | --- | --- |
| `ClusterUsage` (`mcp/internal/observability/usage.go`), `get_cluster_resource_usage[_history]`, cluster page | node-exporter CPU/memory/filesystem joined to `kube_node_info`; KSM capacity, requests, limits | `cluster-resources`: `cluster-cpu`, `cluster-memory`, `cluster-root-filesystem`, `node-cpu`, `node-memory` |
| Cluster I/O card (`ui/app/cluster/components/cluster-io.tsx`) | per-node network/disk rates, virtual interfaces and partitions excluded | `node-network`, `node-disk-ssd`, `node-disk-ssd-iops`, `node-disk-hdd`, `node-disk-hdd-iops` |
| Nodes card, node page (`nodes-card.tsx`, `get_node`) | per-node figures | `cluster-resources` with `vars="node=NODE"`; Node inventory stays in Kubernetes |
| `ClusterHealth` (`cluster_health.go`) | composes `ClusterUsage` | Metrics from the dashboard; health facts from Kubernetes stay in Driftmower |
| `NamespaceResources` (`namespace_resources.go`), namespace page | requests/limits on live Pods, quota, working set, PVC usage | `namespace-resources`: `namespace-cpu`, `namespace-memory`, `namespace-storage` |
| `PodUsage` (`usage.go`), `get_pod_resource_usage[_history]`, pod page | per-container CPU, throttling, memory, network, filesystem, PVCs | `namespace-resources` with `vars="namespace=NS&pod=POD"`: `pod-cpu`, `pod-memory`, `pod-network`, `pod-cpu-throttling`, `pod-phase`, `pod-restarts` |
| `WorkloadResources` (`workload_usage.go`), workload page | per-Pod usage vs requests/limits | `namespace-resources` with one `pod=` per Pod of the workload |
| Volumes (`volumes.go`), `list_volumes` usage figures | `kubelet_volume_stats_*` | `fullest-volumes`, `namespace-storage`; PV/PVC inventory stays in Kubernetes |
| `prometheus-resource-usage-card.tsx`, Prometheus graph links (`ui/lib/features/prometheus`) | links to the Prometheus UI | Embedded `<anafarg-dashboard>`; links open the Anafarg dashboard |

Semantics kept from Driftmower:

- Host figures count Kubernetes nodes only (`where: kube_node_info`), excluding routers and other probed hosts.
- Requests and limits count Running and Pending Pods only (`where: kube_pod_status_phase`).
- Disk totals count whole disks, excluding partitions and device-mapper layers.
- Network totals exclude loopback and virtual interfaces.
- Missing samples stay gaps, never zero.

CPU used is the rate of non-idle time, the same as Driftmower's `1 − idle` per CPU.

Not ported yet:

- TopoLVM volume groups. The test installation has no `topolvm-node` job, so this was not verified.
- Node boot time.
- Pod QoS breakdown.
- Per-Pod PVC usage through `kube_pod_spec_volumes_persistentvolumeclaims_info`. This needs a many-to-one join beyond `where`/`enrich`.
- MinIO bucket usage per namespace.

## What stays in Driftmower

- Executive Summary and its signal/drift/CVE/ServiceAccount history (`signal_history.go`, `drift_history.go`, `outdated_workloads.go`, `image_scan_statuses.go`, security metrics). These are the next candidates.
- Loki log rates.
- Alertmanager listings and silences.
- Kubernetes inventory.

## Embedding

```html
<script type="module" src="https://anafarg.CLUSTER/embed/anafarg.js"></script>
<anafarg-dashboard src="https://anafarg.CLUSTER" name="namespace-resources"
                   vars="namespace=shop&pod=api-7c9d-x2" range="6h" hide-title></anafarg-dashboard>
```

Set `element.getToken = async () => accessToken`. The token is a Passmower access token for Anafarg's audience (`ANAFARG_AUDIENCE`), the same way the Driftmower UI already obtains MCP tokens. Anafarg must list the Driftmower origin in `ALLOWED_ORIGINS`. Without a token, the element falls back to an existing Anafarg session cookie.

- **Hidden selectors.** Variables passed in `vars` are hidden; the rest stay selectable.
- **Cluster and region.** These are external labels: Driftmower picks the Anafarg instance of the selected cluster.
- **Errors.** RBAC denials render as "No access" in the panel. A namespace the user cannot list Pods in shows only cluster-scoped series and says "your namespaces".

## Removal order

1. **Deploy and authenticate.** Driftmower's chart depends on Anafarg's, sharing the Passmower issuer. The Driftmower UI requests an Anafarg-audience token, and Anafarg allows the Driftmower origin.
2. **Embed.** Replace the UI cards above with embedded dashboards.
3. **Switch the MCP tools.** The usage tools call Anafarg's frame JSON (`/api/v1/dashboards/NAME/panels/ID`, `/api/v1/charts/NAME/frame.json`) as the caller, instead of PromQL. They authenticate with a ServiceAccount token plus impersonation, as described in [DESIGN.md](../../DESIGN.md).
4. **Remove the old paths.** Delete the PromQL in `usage.go`, `workload_usage.go`, `namespace_resources.go` and the Prometheus parts of `cluster_health.go` and `volumes.go`. Then remove the `list pods` metric gate, which Anafarg's tenant scoping replaces.
5. **Replace `query_metrics`.** Swap it and the Prometheus gateway for Anafarg catalog and chart tools.
