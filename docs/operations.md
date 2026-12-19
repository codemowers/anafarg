# Operations

Installing, configuring and developing Anafarg. Architecture is in [DESIGN.md](../DESIGN.md); ingestion requirements for multi-user installations are in [Prometheus multitenancy](prometheus-multitenancy.md).

## Kubernetes deployment

Prerequisites: the namespace, the Prometheus Operator and a `Prometheus` resource, an Ingress controller, a certificate issuer and CA trust. Authentication requires an OIDC provider; the default Passmower integration also requires its operator and OIDCClient CRD.

The chart installs the CRDs, the Deployment, Service, ServiceAccount and Ingress, the ServiceAccount's RBAC, the `anafarg-viewer` ClusterRole bound to `system:authenticated`, and, when enabled, the Passmower OIDCClient, the bundled dashboards named in `provision.dashboards` (all of `chart/files/<name>/` by default), and the `cluster-resources-wall` link (`provision.links`).

Tags `vX.Y.Z` publish the multi-arch image `ghcr.io/codemowers/anafarg` and the chart `oci://ghcr.io/codemowers/charts/anafarg` at version `X.Y.Z`, with the image pinned by digest. Helm does not upgrade resources in `crds/`, so apply them separately on installation and upgrades:

```sh
kubectl --context "$KUBE_CONTEXT" apply --server-side --force-conflicts -f chart/crds/
helm upgrade --install anafarg oci://ghcr.io/codemowers/charts/anafarg --version X.Y.Z \
  --kube-context "$KUBE_CONTEXT" --namespace monitoring --reset-values \
  -f chart/values.CLUSTER.yaml --wait --timeout 5m
```

Base values, including resource requests and limits, are in `chart/values.yaml`. Keep installation overrides in `chart/values.CLUSTER.yaml`, which Git ignores. To deploy a local build, use `./chart` and `--set-string image=REFERENCE`, preferably by digest. `imageRegistry` optionally prefixes short image names; `imagePullSecrets`, `env` and `secretEnv` configure registry access and runtime settings. `ingress.host` defaults to the release name; set `oidc.uri` to the public URL when hostname expansion or an external Ingress supplies the actual hostname.

For a multi-user installation, configure ingestion labels and admission together with `AUTH_MODE=rbac`; see [Prometheus multitenancy](prometheus-multitenancy.md).

Skaffold uses `chart/values.yaml` directly. Set the target context, `SKAFFOLD_DEFAULT_REPO`, `ANAFARG_HOST` and optional `PROMETHEUS_EXTERNAL_URL` in the ignored `skaffold.env` (see `skaffold.env.example`); no local values file is needed. Its deployment settings select Traefik ingress, Cilium API access and amd64 nodes. Deployments use the resolved image digest. `skaffold dev` removes its Helm release on exit.

## OIDC

Anafarg uses provider discovery, Authorization Code with PKCE and a backend cookie session; the browser receives no tokens. The provider must support a confidential web client and an HTTPS callback at `<oidc.uri>/auth/callback`. Bearer embedding requires issuer-signed JWT access tokens with Anafarg's audience; opaque access tokens are not supported.

`oidc.passmower.enabled` defaults to `true`: the chart creates a Passmower OIDCClient and reads its generated `oidc-client-<release>-owner-secrets` Secret. `oidc.displayName`, `oidc.allowedGroups` and `oidc.useIngressRef` (which requires Passmower ingress discovery) configure it.

For another provider, register the client, store its secret in a Secret in the release namespace and configure:

```yaml
oidc:
  enabled: true
  passmower:
    enabled: false
  uri: https://anafarg.example
  issuerURL: https://identity.example
  clientID: anafarg
  existingSecret: anafarg-oidc
  clientSecretKey: client-secret
  scopes: [openid, profile, email]
```

Add provider-specific scopes, such as `groups`, when Kubernetes claim mapping needs them. In `rbac` mode, `auth.kubernetes` must match kube-apiserver's OIDC flags; `auth.mode: oidc` grants every verified login read access to everything; `oidc.enabled: false` requires anonymous mode. Restart the Deployment after the client secret rotates; sessions derived from the old secret become invalid.

## Runtime configuration

| Setting | Purpose |
| --- | --- |
| `AUTH_MODE` / `-auth-mode` | `rbac` (default), `oidc` (any login reads everything) or `anonymous` |
| `OIDC_ISSUER_URL` / `OIDC_IDP_URI`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_CLIENT_URI`, `OIDC_AVAILABLE_SCOPES` | OIDC provider and client; `OIDC_IDP_URI` wins when both issuer settings are set. The callback is `OIDC_CLIENT_URI/auth/callback` unless `OIDC_REDIRECT_URI` is set |
| `ANAFARG_AUDIENCE`, `ALLOWED_CLIENT_IDS` | Bearer tokens from embedders: required audience (default: the app URL), accepted clients |
| `ALLOWED_ORIGINS` | Origins allowed to call the API from browser embedders |
| `KUBERNETES_USERNAME_CLAIM`, `_USERNAME_PREFIX`, `_GROUPS_CLAIM`, `_GROUPS_PREFIX` | Must match kube-apiserver; defaults `sub`, `<issuer>#` (empty for `email`), `groups`, no group prefix |
| `SESSION_KEY` | Optional session key material; otherwise derived from the client secret |
| `DEFAULT_PROMETHEUS` | Prometheus for resources without `prometheusRef` (default `monitoring/prometheus`) |
| `PROMETHEUS_URLS` | `namespace/name=url` overrides, comma-separated |
| `PROMETHEUS_EXTERNAL_URL` | Browser-facing URL of the default Prometheus; enables query links in Explore and chart details |
| `RESOURCES_DIR`, `KUBECONFIG`, `KUBE_CONTEXT`, `KUBERNETES_ENABLED` | Development: file resources, kubeconfig, or no Kubernetes |
| `LISTEN` | Listener |
| `MAX_SERIES`, `MAX_POINTS`, `MAX_RANGE` (default `90d`), `TIMEZONE` | Query limits and rendering timezone |

The image is `scratch` with one static binary, running as UID 65532 on port 8787. The cluster provides CA trust; tzdata is embedded.

## Local development

Forward Prometheus and run without Kubernetes or a login:

```sh
kubectl -n monitoring port-forward svc/prometheus-operated 19090:9090
CGO_ENABLED=0 go build -o .build/anafarg ./cmd/anafarg
.build/anafarg -listen 127.0.0.1:8788 \
  -auth-mode anonymous -no-kube -resources chart/files \
  -prometheus monitoring/prometheus=http://127.0.0.1:19090
```

`-resources` takes comma-separated directories and reloads them on change; unlisted links need `metadata.uid` and `-link-key-file` (at least 32 bytes). Instead of `-no-kube`, `-context NAME` resolves Prometheus resources, monitors and SubjectAccessReviews through your kubeconfig.

```sh
go test ./...
for test in ui/test_*.mjs; do node "$test"; done
make lint-schema lint-yaml
```

`make generate-schema` regenerates the structural CRDs and browser capability metadata from Go types. `make fmt-yaml` formats plain YAML in two-space block style; Helm templates are excluded. Schema changes are breaking: update Git manifests and redeploy, as Anafarg does not migrate old resources.
