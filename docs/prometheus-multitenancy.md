# Prometheus multitenancy

The recommended setup is a platform-managed, queryable Prometheus behind Anafarg in `rbac` mode. Kubernetes decides which namespaces a person may read; Prometheus Operator and admission establish trustworthy series labels; Anafarg applies that person's scope to every query. Namespace ownership must be established before ingestion. A dashboard filter or a hidden legend label cannot establish it afterwards.

| Layer | Responsibility |
| --- | --- |
| Kubernetes RBAC and OIDC | Identify the caller consistently with kube-apiserver; authorize dashboard access and `list pods` in each namespace. |
| Prometheus resource | Choose which monitors/rules are accepted, enforce tenant namespace labels, declare trusted exceptions and a default scrape class. |
| Admission and namespace ownership | Restrict monitor/rule configuration so tenant authors cannot bypass the label contract or use the shared scraper's privileges. |
| Exporters and monitor relabelings | Describe the resource being measured: its real namespace, stable node identity, device and other dimensions. |
| Anafarg | Check resource access, derive namespace scope with SubjectAccessReviews, and validate exact job and namespace matchers on every selector, including joins and label lookups. |
| Network access | Keep unfiltered Prometheus access restricted to trusted backends and administrators; prevent a direct-query bypass around Anafarg. |

## Label contract: resource namespace, exporter job, stable node

For trusted platform exporters, `namespace` means the namespace of the **resource described by the sample**. It is not the namespace where the exporter Pod or monitor happens to run. For tenant-authored monitors, the operator stamps the monitor's own namespace onto their samples, regardless of what the target claims.

| Series | Expected labels | Private dashboard visibility in `rbac` mode |
| --- | --- | --- |
| Node CPU, RAM and disks | Stable `node`; no `namespace` | Every viewer authorized to read that dashboard, even without namespace access. |
| kube-state-metrics Pod requests/limits | The Pod's `namespace` and `pod` | Viewers who may `list pods` in that namespace. |
| kube-state-metrics node information | Stable `node`; no `namespace` | Every authorized dashboard viewer. One exporter job can contain both node and namespaced series. |
| kubelet/cAdvisor container usage | The workload's `namespace`, `pod` and `container` | Viewers who may `list pods` in the workload namespace. |
| Application metrics from a monitor in `shop` | Operator-enforced `namespace="shop"`; job owned by `shop` | Viewers who may `list pods` in `shop`. |
| Platform recording rules | Preserve the subject namespace for tenant results; deliberately omit it only for shared cluster results | Determined by the stored output labels, just like raw metrics. |

An absent or empty namespace is intentionally shared in private dashboard queries. Removing it from tenant data would publish that data to every dashboard viewer. Conversely, attaching `namespace="kube-system"` to node-exporter metrics would hide those node metrics from viewers without access to `kube-system`.

Keep `job` as the scrape-source identity. Give tenant jobs a namespace-qualified name such as `shop/api`; preserve established platform jobs such as `kube-state-metrics` and `monitoring/node-exporter`. Charts reference the discovered job exactly. Use `node` for a stable Kubernetes node name, `instance` for the scrape endpoint, and `pod`/`container` for workloads where they are genuine dimensions. Presentation may shorten names, but does not change authorization. Fix labels in the monitor, not through dashboard-specific query relabeling.

`cluster` and `region` are platform-controlled Prometheus external labels and routing context, not replacements for namespace authorization. They need not be attached to every local sample.

## Prometheus Operator: enforcement and narrowly trusted exceptions

Set `spec.enforcedNamespaceLabel: namespace`. The operator enforces the originating namespace for selected tenant scrape objects and rules; `excludedFromEnforcement` exempts explicitly trusted objects. Its namespace-enforcement metric relabeling runs after scrape-class and monitor metric relabelings. See the [Operator API reference](https://prometheus-operator.dev/docs/api-reference/api/) for the installed version's fields and ordering.

Prefer named-object exceptions. A whole-namespace exception is appropriate only when administrators exclusively control all monitors and rules there. Creating a monitor in an exempt namespace is a privileged operation, even if the monitor itself is namespaced. Keep exemption lists, scrape-class trust lists and admission exemptions consistent; adding an ordinary application namespace to those lists grants ingestion authority, not just read access.

The following is a `Prometheus.spec` fragment. It exempts the node-exporter monitor used below; add separate, reviewed exceptions for the actual kube-state-metrics, kubelet and platform-rule objects in the installation. The scrape-class example treats `monitoring` and `kube-system` as administrator-owned target namespaces; adapt the list to the cluster.

```yaml
enforcedNamespaceLabel: namespace
excludedFromEnforcement:
  - group: monitoring.coreos.com
    resource: podmonitors
    namespace: monitoring
    name: node-exporter
scrapeClasses:
  - name: namespaced-jobs
    default: true
    relabelings:
      - sourceLabels: [__meta_kubernetes_namespace]
        regex: monitoring|kube-system
        targetLabel: __tmp_trusted_namespace
        replacement: "true"
      - sourceLabels: [__tmp_trusted_namespace, __meta_kubernetes_namespace, job]
        separator: ";"
        regex: ";([^;]+);([^/;]+)"
        targetLabel: job
        replacement: "$1/$2"
```

The default class runs before monitor-specific relabelings. It prefixes jobs outside the trusted target namespaces and leaves already namespace-qualified jobs alone. This requires admission to keep tenant monitors in their own namespace and prevent them from replacing or removing the resulting job label or opting into another scrape class. Check the generated Prometheus configuration as well as the CR: the trust decision here uses discovered target namespace metadata, whereas enforcement exclusions identify the monitor or rule object.

Do not enable global `overrideHonorLabels` or `ignoreNamespaceSelectors` merely to protect tenant monitors without checking the trusted exporters: those global overrides can break the platform's cross-namespace scrapes and workload labels. Apply the tenant restrictions through admission and permit reviewed exceptions only for trusted objects.

## Node-exporter and other platform exporters

Run node-exporter as a platform-owned DaemonSet. Its monitor should assign `node` from Kubernetes discovery and remove the exporter's own Pod metadata from **target labels**:

```yaml
apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: node-exporter
  namespace: monitoring
spec:
  namespaceSelector:
    matchNames:
      - kube-system
  attachMetadata:
    node: true
  selector:
    matchLabels:
      app.kubernetes.io/name: node-exporter
  podMetricsEndpoints:
    - port: web
      relabelings:
        - sourceLabels: [__meta_kubernetes_pod_node_name]
          targetLabel: node
        - action: labeldrop
          regex: namespace|pod|container
```

The matching enforcement exception above is necessary: otherwise the operator would add `namespace="monitoring"` to these samples after relabeling. Apply the same resource semantics to other node-wide exporters. Do not remove namespace labels from their workload-specific metrics.

For kube-state-metrics and kubelet/cAdvisor, remove conflicting exporter/target `namespace`, `pod` and `container` labels before scraping while retaining the labels carried by each workload metric. A blanket metric `labeldrop` would erase the workload boundary. If a trusted monitor needs `honorLabels: true`, that is a reviewed exception; tenant monitors must not choose it. The desired result is `namespace="shop"` on a Pod metric even when the exporter lives in `kube-system`, and no namespace on a node metric from that same exporter.

Review platform recording rules too. `sum by (namespace) (...)` preserves a tenant boundary; a precomputed `sum(...)` without it creates a shared cluster result. Preserve the source job or assign a documented platform recording-rule job when the result is intended for Anafarg. Authorization cannot reconstruct tenant ownership after a recording rule has discarded it.

## Admission, monitor selection and tenant authority

Kubernetes RBAC controls who can create a monitor; it does not constrain fields inside that monitor. For any tenant-authored objects selected by the shared Prometheus, enforce these invariants on create and update, with a bound, denying admission policy:

- Tenant `ServiceMonitor`/`PodMonitor` objects discover only their own namespace. Apply equivalent restrictions to ingress-based Probes and control static Probe targets and address rewriting separately.
- Tenant monitors cannot enable `honorLabels`, select a different `scrapeClass`, assign Probe `jobName`, or create free-form `ScrapeConfig` objects.
- Reserve `job`, `namespace`, `cluster`, `region` and the scrape class's trust markers. Reject direct and dynamic writes, `labelmap`, and `labeldrop`/`labelkeep` rules that could remove the protected job label. Validate both target and metric relabelings, Probe static labels and rule output labels.
- Tenant monitors cannot read Prometheus-container credential files through `bearerTokenFile` or TLS file paths. Any permitted credentials must come from explicitly authorized Secret references.
- Tenant-authored rules need additional controls: checking `rules[].labels` alone does not prevent an expression from synthesizing or replacing labels. Keep unreviewed tenant rules out of the shared Prometheus; use a constrained, reviewed rule-authoring path if they are needed.

Select monitor and rule namespaces explicitly. Namespace labels controlling shared-Prometheus selection must be administrator-managed. Do not allow tenant access to the Prometheus resource, its generated configuration Secrets, additional scrape configuration or trusted monitoring namespaces.

Namespace enforcement does not prove that the scraped data belongs to that namespace: a Probe or redirected scrape can fetch another system and stamp the author's namespace onto the result. Restrict scrape destinations and credential use along with network reach. Fully untrusted sandbox namespaces should not contribute their own monitors or rules to a platform Prometheus with cluster-wide discovery and network access. Namespace-scoped Anafarg kinds and tenant-run Prometheus integration remain planned.

Keep enforcement exclusions, scrape-class trust lists and admission exemptions consistent. A policy that checks reserved field writes alone is insufficient: it must also reject job-removing `labeldrop`/`labelkeep` configurations and control rule expressions before serving as an isolation boundary for untrusted monitor authors.

## Viewer RBAC, sharing and query access

Use `AUTH_MODE=rbac` and configure username/group claims and prefixes to match kube-apiserver. A verified login alone must not grant namespace data. The shipped viewer role grants access to administrator-installed dashboards/charts; ordinary namespace RoleBindings determine where each person may `list pods`. Anafarg's ServiceAccount can query Prometheus and submit SubjectAccessReviews, but those privileges never stand in for the caller's permissions.

For a viewer allowed in `shop`, each private-chart selector includes the exact job and `namespace=~"|shop"`: `shop` plus deliberately shared series with no namespace. Every selector in joins and derived expressions is checked before querying; authorization also runs before cache hits. A cluster-wide `list pods` grant removes namespace filtering. Dashboard variables only narrow this scope. Monitor `get` is an additional gate for Explore, not a prerequisite for viewing an administrator-published dashboard.

Namespace-bounded dashboard links are stricter: they exclude the empty namespace alternative, and charts whose families lack the namespace label are Forbidden and are not queried. A namespace administrator's `DashboardLink` cannot publish node-wide charts. A `ClusterDashboardLink` with `scope: {all: true}` deliberately publishes the dashboard's unfiltered data. Review publication independently of login and read roles; see [sharing](sharing.md).

Keep the raw Prometheus API private to trusted backends and administrators, with NetworkPolicies admitting Anafarg and the required scraper traffic. OIDC in front of Prometheus authenticates a user but does not apply Anafarg's namespace scope. An ordinary viewer with direct, unfiltered Prometheus access can bypass that scope. The [Prometheus security model](https://prometheus.io/docs/operating/security/) treats HTTP query access as access to the stored time series. Likewise, restrict unfiltered federation/Thanos endpoints and Kubernetes proxy/exec/port-forward privileges that would provide equivalent access.

Before treating an installation as RBAC-aligned, check stored series and actual authorization behavior:

1. Node metrics have the expected `node` and job, with no exporter-Pod namespace. Workload metrics from trusted exporters retain their real namespace.
2. A tenant target attempting to emit `namespace="another-team"` is ingested under its own namespace. Attempts to bypass job identity, scrape class or destination restrictions are rejected.
3. A user with `list pods` only in `shop` sees `shop` workload metrics and shared node metrics, but no other namespace's samples or label values. Use the exact OIDC username/groups when checking SubjectAccessReviews or `kubectl auth can-i --as=...`.
4. A namespace-scoped link shows only that namespace and does not query node-only families. A viewer cannot widen either scope through URL variables, splitting, aggregation or joins.
5. Missing enforcement is visible in Anafarg's catalog warning; it must be resolved for a tenant-authored shared-scrape setup. Discovery that cannot read namespace enforcement fails closed for scoped queries. A normal `rbac` deployment must have Kubernetes access; `oidc`, `anonymous` and local `-no-kube` demos do not provide per-namespace viewer isolation.

## Explicit DataSources and archives

An explicit DataSource declares its tenant label instead of requiring a Prometheus CRD. Archive entries must carry a namespace and a valid finite UTC range. Namespaced sources discover only their own namespace; Explore filters dataset metadata by the viewer’s pod-list scope and requires get on the source resource. Selection adds the tenant matcher and exact catalog-supplied dataset label matchers to every expression leaf, on top of the existing viewer scope. Missing archive namespace metadata fails closed and never becomes shared cluster data. [Source contracts](data-sources.md) describe credential and query resolution.
