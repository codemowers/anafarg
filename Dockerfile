# Static, cgo-free Go build. The final image contains only the binary: CA
# trust is mounted at runtime by the cluster's admission policy, and tzdata
# is embedded in the binary.
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY ui ./ui
ARG TARGETOS TARGETARCH
ARG SOURCE_REVISION=development
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.revision=${SOURCE_REVISION}" -o /out/anafarg ./cmd/anafarg

FROM scratch
ARG SOURCE_REVISION=development
LABEL org.opencontainers.image.title="Anafarg" \
    org.opencontainers.image.description="Declarative Prometheus dashboards" \
    org.opencontainers.image.revision=$SOURCE_REVISION
COPY --from=build --chmod=0555 /out/anafarg /anafarg
USER 65532:65532
EXPOSE 8787 8789
ENTRYPOINT ["/anafarg"]
