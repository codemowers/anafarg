# Project instructions

Read `AGENTS.local.md` when present for local deployment targets and environment instructions. That file is Git-ignored; keep installation-specific details there.

- Backward compatibility is not a project requirement. Do not add compatibility shims, deprecated aliases, legacy fallbacks or automatic chart/dashboard migrations. Git manifests are authoritative; owners adapt them to the current schema and redeploy. Remove obsolete fields and code directly. When a schema reset is requested, delete installed chart resources and recreate them from current manifests instead of migrating them.
- Follow [DESIGN.md](DESIGN.md) for the product architecture and [docs/visualization.md](docs/visualization.md) for metric inference, rendering, Explore breakdowns and dashboard behavior. Publication and ingestion contracts live in [docs/sharing.md](docs/sharing.md) and [docs/prometheus-multitenancy.md](docs/prometheus-multitenancy.md). Keep product specifications in those documents rather than duplicating them here.
- Native Go only: no cgo or C imports; build with `CGO_ENABLED=0`. Keep the browser UI and embeddable components dependency-free ES modules without a build step.
- Generate CRD structure and browser capability metadata from Go with `make generate-schema`; check with `make lint-schema`. Format plain YAML with `make fmt-yaml`; check with `make lint-yaml`. Do not hand-edit generated schema output.
- Keep general-purpose bundled dashboards in `chart/files/`. Keep optional application examples in `examples/`, outside automatic Helm provisioning. Removing resources from the public bundle does not authorize deleting independently managed installation dashboards.
- Do not change Driftmower unless requested; the optional integration plan is in [docs/integrations/driftmower.md](docs/integrations/driftmower.md).
- Never print or commit generated OIDC Secret values or Docker credentials.
