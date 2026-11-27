# Dashboard links

Status: implemented. `ClusterDashboard.spec.access` was removed without migration.

## Goals

- A dashboard is authored once. Sharing it never means copying its layout.
- Dashboards are always private: login plus RBAC, as today.
- Publishing is a separate object with its own RBAC verb, so authoring and publishing are different permissions.
- Namespace admins can publish their own namespace's data, and only that, from dashboards an administrator has made shareable.
- A link narrows what is shown without changing the layout. A chart that would cross the link's boundary renders "No access" in its slot.

## Kinds

| Kind | Scope | Created by | May link | Data boundary |
| --- | --- | --- | --- | --- |
| `ClusterDashboardLink` | Cluster | Cluster administrators | Any `ClusterDashboard` | `spec.scope`: all, or a namespace list |
| `DashboardLink` | Namespace | Namespace admins (aggregated to `admin`) | A `ClusterDashboard` with `spec.sharing.namespaced: true` | Its own namespace, fixed |

A future namespaced `Dashboard` is linked by a `DashboardLink` in the same namespace with the same boundary.

### ClusterDashboardLink

```yaml
apiVersion: anafarg.codemowers.io/v1alpha1
kind: ClusterDashboardLink
metadata: {name: cluster-resources-wall}
spec:
  dashboardRef: {name: cluster-resources}
  access: {mode: unlisted}        # unlisted (default) or public
  rotation: ""                    # change to issue a new token
  scope: {all: true}              # required: {all: true} or {namespaces: [a, b]}
  vars: {}                        # label -> [values]; pinned
  time: {range: 1h, updateInterval: 15s}
  scroll: false
```

### DashboardLink

```yaml
apiVersion: anafarg.codemowers.io/v1alpha1
kind: DashboardLink
metadata: {name: wall, namespace: team-a}
spec:
  dashboardRef: {name: namespace-resources}   # ClusterDashboard
  access: {mode: unlisted}
  rotation: ""
  vars: {}
  time: {range: 6h}
  scroll: false
```

A `DashboardLink` has no `scope`; its boundary is `metadata.namespace`.

### Fields

- **`dashboardRef.name`:** the dashboard. It is resolved on every request, so dashboard edits show up immediately and deleting the dashboard breaks the link ("Dashboard not found").
- **`access.mode`:** `unlisted` (default) is served at `/d/TOKEN/`. `public` is served at `/public/NS/NAME/` for `DashboardLink` and `/public/-/NAME/` for `ClusterDashboardLink` (`-` is not a valid namespace).
- **`rotation`:** an opaque string that is part of the token input. Changing it revokes the old URL and issues a new one.
- **`scope`** (`ClusterDashboardLink` only, required): `{all: true}` reads unfiltered; `{namespaces: [...]}` applies the exact namespace boundary below. Exactly one of the two must be set (CEL).
- **`vars`:** pins dashboard variables. A pinned variable's picker is hidden and its URL parameter is rejected with 400. Unpinned variables stay selectable, including through `anafarg-fb -var`. Pinned labels must be dashboard variables. Pinned values on the namespace label must lie inside the boundary. A `DashboardLink` pins the dashboard's namespace-label variable, if it has one, to its own namespace automatically.
- **`time`, `scroll`:** override the dashboard's defaults for this link only. Viewers may still pick another range, as today.

### ClusterDashboard changes

- `spec.access` is removed.
- `spec.sharing.namespaced: true` lets `DashboardLink`s reference the dashboard. Without it a `DashboardLink` page renders "Not shareable".

## Data boundary

Two layers apply to every link with a namespace boundary (every `DashboardLink`, and a `ClusterDashboardLink` with `scope.namespaces`).

### 1. Per-chart gate: Forbidden

Before any chart is compiled, Anafarg collects every family the chart reads: main series, `combine` operands, reference series, `where` and `enrich`. Using the label names discovery reports for each family:

- If any family has no series carrying the namespace label, the chart is **forbidden**. No query is sent. The panel keeps its layout slot and renders `frame.ErrForbidden` ("No access") with the reason, e.g. *node_cpu_seconds_total (monitoring/node-exporter) has no namespace label; this link shows only namespace team-a*.
- If label names are unknown (the label lookup failed), the chart is forbidden. It fails closed.

Label names come from the Prometheus label-names API over the last hour, cached for ten minutes, so a family with no series in that hour is also forbidden.

The decision is per chart, not per series: a chart is shown whole or not at all.

### 2. Exact namespace matcher

Permitted charts compile with `compile.Scope{Namespaces: [...], Strict: true}`:

- Strict scope emits `namespace="team-a"` (or `namespace=~"a|b"`), **without** the empty alternative that `rbac` viewers get. Series with no namespace never match.
- `compile.Check` requires exactly that matcher on every selector of a strict scope.
- Families where only some series carry the label, such as cAdvisor `container_*` with root-cgroup series, are permitted by layer 1. Layer 2 drops their unlabelled series.

Layer 1 makes the boundary visible. Layer 2 is the guarantee: even if layer 1 misjudged a family, nothing outside the namespace is read.

The namespace label is the Prometheus resource's `enforcedNamespaceLabel`, as for `rbac` viewers. Its trust comes from the same cluster guarantees (enforced label, trusted exporter namespaces, scrape class job prefix, admission).

`ClusterDashboardLink` with `scope: {all: true}` skips both layers: the administrator chose the dashboard and its publication.

Joined labels on namespaced series, such as `kube_pod_info`'s `node`, are visible. They describe the namespace's own pods.

### Bundled dashboards

- `namespace-resources`: all ten charts read kubelet `container_*` / `kubelet_volume_stats_*` and kube-state-metrics pod, PVC and quota families, all namespace-labelled. It gets `sharing.namespaced: true` and renders completely through a `DashboardLink`.
- `cluster-resources`: no opt-in, so not shareable from namespaces. Through a namespace-scoped `ClusterDashboardLink` its node-exporter charts would render "No access".

## Tokens

```
mac   = HMAC-SHA256(key, "anafarg-link\x00" + kind + "\x00" + uid + "\x00" + rotation)
token = 16 Base58 digits of mac read as a big-endian integer (least significant first)
```

- **Format:** 16 characters from the Base58 alphabet `123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz`. That is every digit and letter except `0`, `O`, `I` and `l`, so a URL read off a screen and typed on a TV remote has no 0/O or 1/I/l confusion, and has no punctuation that breaks on double-click selection. 58¹⁶ ≈ 2⁹³·⁷. Reducing the 256-bit MAC modulo 58¹⁶ adds negligible bias. A URL is `/d/` plus 16 characters, e.g. `/d/7Kx3mQ9vRb2WzHfN/`.
- **Parsing:** a token that is not exactly 16 Base58 characters returns 404 without a lookup.
- **Key:** 32 random bytes from Secret `anafarg-link-key` in Anafarg's namespace, generated by Helm on install and kept on upgrade (`lookup`). It is mounted into the pod, so the ServiceAccount no longer needs to read Secrets.
- **Lookup:** a token → link map is rebuilt whenever the resource store changes. Comparison is constant-time.
- **`kubectl apply`, Helm upgrade and GitOps sync** keep the UID, so the URL survives spec edits.
- **Revocation:** delete the link, change `rotation`, or replace the key (revokes every link). Recreating an object with the same name gets a new UID and therefore a new URL; an old URL never comes back.
- **Local development:** `-link-key-file` supplies the key. Links loaded with `-resources` must set `metadata.uid`.

Public links need no token. Their URL is the name.

## Who sees the URL

- **`GET /api/v1/links`** (login required) lists the links the caller may `get`, as reviewed by SubjectAccessReview per namespace and for `clusterdashboardlinks`. Each entry has its URL, target dashboard, boundary, and the charts that would render forbidden.
- **`/links`** in the UI shows that list with copy buttons. A dashboard's "Share" tab opens it filtered to that dashboard.
- **In `anonymous` and `oidc` modes** every user sees every link, consistent with those modes reading everything.

Shipped ClusterRoles:

| ClusterRole | Grants | Aggregated to |
| --- | --- | --- |
| `anafarg-link-admin` | `dashboardlinks`: get, list, watch, create, update, patch, delete | `admin` |
| `anafarg-cluster-link-admin` | `clusterdashboardlinks`: all verbs | none; bound by administrators |

`view` and `edit` get nothing: whoever can read a link can share its URL, so reading one is publishing.

Being allowed to create a `DashboardLink` in N means being allowed to publish N's namespace-labelled metrics. Namespace admins can already read those through `list pods`.

## Routes

Main and display listeners, both unauthenticated:

| Route | Link |
| --- | --- |
| `/d/TOKEN/`, `…/legacy`, `…/dashboard.{png,jpg,svg,json}`, `…/stream.mjpeg` | Unlisted, either kind |
| `/public/NS/NAME/…` | Public `DashboardLink` |
| `/public/-/NAME/…` | Public `ClusterDashboardLink` |

The following is unchanged: link routes expose only dashboard outputs, never standalone charts or the API; responses are `no-store` with `Referrer-Policy: no-referrer`; MJPEG re-resolves the link, its dashboard and the opt-in on every frame. `anafarg-fb` needs no changes.

Error pages:

| Condition | Message |
| --- | --- |
| Unknown token or name, link deleted, rotated or key replaced | "Display link revoked" (404) |
| Dashboard missing | "Dashboard not found" |
| `DashboardLink` target lacks `sharing.namespaced` | "Not shareable" |
| Chart crosses the boundary | "No access" panel with reason, layout unchanged |

## Cache and authorization

- The scope key gains the strict flag (`=team-a` vs `team-a`), so link frames never share cache entries with `rbac` viewers' frames.
- Link resolution and the per-chart gate run before every cache hit, as authorization does today.

## Service permissions

The ServiceAccount gains get, list and watch on both link kinds. It loses get on Secrets.

## Status

Anafarg writes each link's status (`update` on the `/status` subresources), on every resource change and every minute, and only when it changed:

- `url`: the full URL, prefixed with `PUBLIC_URL` (default `OIDC_CLIENT_URI`), or the path alone.
- `charts`: shown/total charts, from compiling every chart under the link's scope without querying data.
- `forbidden`: the charts that render "No access", with reasons.
- `Ready` condition: `Published`, `PartiallyForbidden`, `NotShareable`, `DashboardNotFound`, `Invalid`, `NoLinkKey` or `DiscoveryFailed`.

```
$ kubectl get dashboardlink -n team-a
NAME   DASHBOARD             ACCESS     READY   CHARTS   URL                                        AGE
wall   namespace-resources   unlisted   True    10/10    https://anafarg.example/d/7Kx3mQ9vRb2WzHfN/   2m
```

`-o wide` adds the condition message. The URL in status is visible to whoever may `get` the link, the same audience as `/links`.
