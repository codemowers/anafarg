# Dashboard examples

These resources are applied explicitly; the Helm chart does not install them.
Adapt their Prometheus references, jobs and label matches to your installation.

## Model server dashboard

`llama/` contains the llama.cpp dashboard and all its chart dependencies:
model-server metrics, container memory and DRM exporter GPU metrics. It expects the corresponding exporters and scrape jobs; remove or
adapt panels for metrics your installation does not provide.

```sh
kubectl --context "$KUBE_CONTEXT" apply --server-side -f examples/llama/
```

Apply these resources independently of the Anafarg Helm release. Upgrading the
application does not require re-creating independently managed dashboards.
