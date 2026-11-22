# Anafarg

Prometheus metric discovery with automatic charts, a single global fuzzy search, type/family filters, scrape-source and exporter-image attribution, and optional metadata enrichment. The current implementation is in `spike/`; [DESIGN.md](DESIGN.md) describes the larger declarative Kubernetes design.

The packaged service defaults to `http://prometheus-operated.monitoring.svc:9090` and OIDC authentication. Its Helm chart registers an application with an existing Passmower installation. The example deployment uses namespace `monitoring` and the short Ingress hostname `anafarg`.

## Docker image

```sh
docker build -t anafarg:local .
```

The image contains Python, hash-locked OIDC dependencies, and the application assets. It listens on port 8787 over IPv4 and IPv6 when using the image's default command. Run as a non-root UID with a read-only filesystem. CA trust is mounted at runtime; the target cluster's admission policy supplies its trusted bundle.

To use the existing laptop Prometheus port-forward without authentication:

```sh
docker run --rm --read-only --cap-drop ALL --user 65532:65532 \
  --network host \
  -e AUTH_MODE=anonymous \
  -e PROMETHEUS_URL=http://127.0.0.1:19090 \
  anafarg:local --host 127.0.0.1 --port 8788
```

Open `http://127.0.0.1:8788`. This host-network example is for Linux. The currently built development image targets amd64; the Dockerfile is architecture-neutral, and `deploy/ee-lte-1.values.yaml` selects amd64 nodes for that build.

## Kubernetes deployment

The namespace, Passmower operator/CRDs, Ingress controller, certificate issuer, trust bundle, and Prometheus instance must already exist. The application chart owns its Deployment, Service, ServiceAccount, Ingress, OIDCClient registration, and optional NetworkPolicies. The ee-lte-1 values allow ingress from Traefik and egress to DNS, Prometheus, and HTTPS for OIDC within the namespace's default-deny policy. It installs no shared infrastructure.

The Skaffold workflow builds with the local Docker daemon and pushes using your
Docker login. Helm renders the chart, and kubectl applies the resources. Configure the target
context, namespace, and image repository from the example:

```sh
cp skaffold.env.example skaffold.env
set -a
. ./skaffold.env
set +a
skaffold dev
```

The example targets `ee-lte-1.codemowers.io`, namespace `demo`, with
images under `less.registry.ee-lte-1.codemowers.io/demo`. Run
`docker login less.registry.ee-lte-1.codemowers.io` before building. The deployment
namespace needs a Docker image pull Secret named `registryless-pull` with
credentials for that registry.
The build uses Docker's default builder and containerd image store with OCI
media types selected through Skaffold's `docker.cliFlags`. Provenance and SBOM
attestations are disabled because Registryless does not accept image indexes.
Skaffold uses `deploy/ee-lte-1.values.yaml` and supplies the built image's full
reference to `image.reference`. Use `skaffold run` for a single build and deploy.
`skaffold dev` removes its resources on exit; use `skaffold run` for a deployment
that stays running.

For a release managed directly with Helm instead of Skaffold:

Build/push to a development registry, then pass the resulting immutable reference at release time:

```sh
helm upgrade --install anafarg ./chart \
  --kube-context ee-lte-1.codemowers.io \
  --namespace monitoring \
  -f deploy/ee-lte-1.values.yaml \
  --set-string image.reference="$IMAGE_REFERENCE" \
  --wait --timeout 5m
```

`ingress.host` defaults to `anafarg`. On ee-lte-1, admission expands this to `anafarg.monitoring.ee-lte-1.codemowers.io` and supplies TLS settings. The chart derives the OIDCClient's application and callback URLs from the same value; admission expands those URLs consistently. Passmower then generates `OIDC_CLIENT_URI`. Set `oidc.useIngressRef=true` only on platforms where Passmower ingress discovery is enabled. Other clusters must supply their own hostname/TLS configuration when equivalent admission defaults are absent.

The chart reads named keys from Passmower's `oidc-client-<release>-owner-secrets` Secret. No credentials go into values, image layers, or application manifests. Restart the Deployment after generated credentials rotate:

```sh
kubectl --context ee-lte-1.codemowers.io -n monitoring rollout restart deployment/anafarg
```

OIDC uses a browser session with Authorization Code and PKCE. ID tokens are verified against the provider's signing keys, issuer, audience, nonce, and expiry. Only a small identity session goes into a Secure, HttpOnly, SameSite cookie; ID/access tokens are discarded after login. Cookies are encrypted and work across replicas. Sign-out uses a CSRF token and same-origin POST. Health checks stay public; protected APIs return 401 rather than login HTML. A missing OIDC configuration fails startup instead of falling back to anonymous access.

This is basic login protection: all users admitted by the OIDCClient can explore the configured Prometheus data. Kubernetes viewer/query authorization from the design is not implemented. Optional Passmower group restrictions can be supplied through `oidc.allowedGroups`. To run an explicitly anonymous development deployment, set `oidc.enabled=false`.

## Runtime configuration

| Setting | Purpose |
| --- | --- |
| `PROMETHEUS_URL` or `--prometheus` | Query endpoint; defaults to operated Prometheus in monitoring |
| `AUTH_MODE` or `--auth-mode` | `oidc` by default, or explicit `anonymous` |
| `HOST`, `PORT`, `--host`, `--port` | Listener; container command selects dual-stack `::` |
| `OIDC_IDP_URI` or `OIDC_ISSUER_URL` | Exact HTTPS issuer |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | Generated confidential-client credentials |
| `OIDC_CLIENT_URI` | Application URL; callback derives as `/auth/callback` |
| `OIDC_REDIRECT_URI` or `OIDC_REDIRECT_URIS` | Optional explicit callback override |
| `OIDC_AVAILABLE_SCOPES` | Provider scopes, with openid required |
| `SESSION_KEY` | Optional separate session-key material; otherwise purpose-specific keys derive from the client secret |
| `REQUESTS_CA_BUNDLE` | Runtime CA trust for OIDC HTTPS requests |

## Development and checks

```sh
uv venv .venv
uv pip install --python .venv/bin/python --require-hashes -r spike/requirements.lock
.venv/bin/python -m unittest discover -s spike -p 'test_*.py'
node spike/test_search.mjs
node spike/test_labels.mjs
node spike/test_units.mjs
```

For local execution, explicitly choose the existing forward and anonymous mode:

```sh
python3 spike/server.py --auth-mode anonymous --prometheus http://127.0.0.1:19090
```

See [spike/README.md](spike/README.md) for discovery heuristics, live checks, metadata joins, limitations, and the managed laptop services.
