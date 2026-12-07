# Anafarg

Declarative Prometheus dashboards for Kubernetes. Administrators install `ClusterChart` and `ClusterDashboard` resources that name discovered metric families; Anafarg infers how to chart each family, compiles the PromQL, and scopes every query to what the viewer may see under Kubernetes RBAC. One Go renderer draws every output: SVG in the browser and embeddable web components, and `anafarg-fb`, a framebuffer and Wayland helper that also serves wall screens to old browsers and media players on its LAN.

- **Discovered metrics:** counters, gauges, histograms, states, info metrics and timestamps get a fitting chart without writing PromQL. `/explore` browses every job and family, and exports what you see as YAML.
- **GitOps only:** dashboards are Kubernetes resources, with no database or editing in the browser.
- **Namespace-scoped access:** each viewer sees series from namespaces where they may `list pods`. Dashboards are private until a link resource publishes them.
- **Bundled dashboards:** cluster and namespace resources, plus an Alerts page with rule inventory and input checks.

## Compared to Grafana and Perses

Grafana and Perses both support dashboards as code. Anafarg focuses on discovered Prometheus metric semantics, Kubernetes namespace authorization and shared rendering across browsers and displays.

| | Grafana | Perses | Anafarg |
| --- | --- | --- | --- |
| Scope | Broad datasource ecosystem for metrics and other data. [Datasources](https://grafana.com/docs/grafana/latest/datasources/) | Prometheus metrics, Tempo traces, Loki logs and Pyroscope profiles through plugins. [Overview](https://perses.dev/docs/perses/latest/overview/) | Prometheus metrics on Kubernetes. |
| Chart definition | Datasource queries and panel configuration. | Panel and query plugins, with PromQL for Prometheus panels. [Dashboard model](https://perses.dev/docs/perses/latest/concepts/dashboard/) | Discovered `{job, metric}` families with typed refinements; inferred rate, units, histogram, state and information views. |
| GitOps and state | Provisioning imports dashboards into its database; source updates overwrite provisioned UI edits. [Provisioning](https://grafana.com/docs/grafana/latest/administration/provisioning/) | CUE/Go SDKs, validation and CLI workflows; the operator synchronizes dashboard/datasource CRDs to Perses instances. [Dashboard as code](https://perses.dev/docs/perses/latest/concepts/dashboard-as-code/), [operator](https://github.com/perses/perses-operator) | Watches ClusterChart and ClusterDashboard resources directly; no dashboard database or synchronization operator. |
| Editing | UI editing, with configurable restrictions for provisioned dashboards. [Provisioning](https://grafana.com/docs/grafana/latest/administration/provisioning/) | UI or code. [Dashboards](https://perses.dev/docs/perses/latest/concepts/dashboard/) | Manifest edits; Explore exports chart or repeated-dashboard YAML. |
| Authorization | Organization, team and resource permissions; datasource and label-based controls depend on edition and configuration. [Access controls](https://grafana.com/docs/grafana/latest/administration/data-source-management/) | Project/global roles and bindings; optional Kubernetes RBAC for namespaces, dashboard CRDs and datasource CRDs. [Authorization](https://perses.dev/docs/perses/latest/concepts/authorization/) | Resource access plus per-selector namespace scoping from the viewer's `list pods` permissions; monitor access additionally gates Explore. |
| Embedding | Panel iframes, subject to deployment and authentication settings. [Sharing](https://grafana.com/docs/grafana/latest/visualizations/dashboards/share-dashboards-panels/) | React/npm components for panels and dashboards. [Embedding](https://perses.dev/docs/perses/latest/embedding-panels/) | Dependency-free chart and dashboard web components with host token and variable bindings. |
| Display rendering | Browser dashboard application and panels. | Browser panel plugins and embeddable components. | One Go renderer for browser SVG and for wall screens through `anafarg-fb` (framebuffer, Wayland, MJPEG/PNG/VLC on the LAN). |

Anafarg deliberately omits logs, traces, other datasource types, plugins and browser editing. To change a dashboard, change its manifest.

## Install

You need the Prometheus Operator with a `Prometheus` resource, an Ingress controller and, for logins, an OIDC provider (Passmower by default). Helm does not upgrade CRDs, so apply them on every upgrade:

```sh
VERSION=0.2.0
helm pull oci://ghcr.io/codemowers/charts/anafarg --version $VERSION --untar
kubectl apply --server-side -f anafarg/crds/
helm upgrade --install anafarg oci://ghcr.io/codemowers/charts/anafarg --version $VERSION \
  --namespace monitoring -f values.yaml --wait
```

The chart's image is pinned by digest and built for amd64 and arm64. Open `https://anafarg.<your domain>/`. To turn off the bundled dashboards, set `provision.dashboards: false`.

Next steps: [operations](docs/operations.md) covers values, OIDC with other providers, runtime settings and local development. [Prometheus multitenancy](docs/prometheus-multitenancy.md) covers what a multi-user cluster needs.

## Documentation

- [DESIGN.md](DESIGN.md): architecture, resource model, authorization and rendering
- [Metric visualization](docs/visualization.md): type inference, Explore, dashboards and alerts
- [Dashboard links](docs/sharing.md): publishing dashboards publicly or by unlisted URL
- [Embedding and displays](docs/displays.md): web components and `anafarg-fb` for walls and old clients
- [Operations](docs/operations.md): deployment, configuration and development
- [Examples](examples/README.md): optional dashboards outside the bundled chart
