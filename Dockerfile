# syntax=docker/dockerfile:1

# The images of AIF, from the repository root:
#
#   docker build -t aif:dev .                                   the Factory (target factory, the default)
#   docker build -t aif-standalone:dev --target standalone .    the Factory with dif beside it
#
# factory: the aif binary and the built web UI in a minimal, non-root image.
# The entrypoint is `aif serve`; in Kubernetes every option comes from the
# arguments and the environment of the manifest (deploy/k8s/factory.yaml), and
# the integrations run in pods of the DIF image (AIF_RUNTIME_IMAGE).
#
# standalone: the same with a dif binary at /app/dif and the process
# orchestrator, so that one container runs everything: the Factory, its
# workbench and one `dif run` per integration. compose.yaml runs it. The dif
# binary comes from the DIF image DIF_IMAGE (default: the DIF release this
# AIF release is tested with); compose.dev.yaml builds it from a DIF checkout
# instead.
#
# Release builds set VERSION and build for linux/amd64 and linux/arm64. Both
# Go and the web UI are built on the build machine's platform and Go
# cross-compiles, so a multi-platform build needs no emulation:
#
#   docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=0.4.0 .
#
# The base images are pinned by tag only. Pin each by digest (FROM image@sha256:...)
# before this image is used in production, so that a rebuild cannot pick up a
# different base.

ARG GO_VERSION=1.27.1
ARG NODE_VERSION=24
ARG DIF_IMAGE=ghcr.io/skin27/dif:0.1.0

# 1. The web UI: a static single-page app (SvelteKit with adapter-static), the
# same for every platform.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-bookworm-slim AS web
WORKDIR /src/web
# The lock file first, so that the dependency layer is cached until it changes.
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. The Factory: one static Go binary (pure Go, SQLite included), no cgo,
# cross-compiled for the target platform.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/aif ./cmd/aif \
    && mkdir -p /out/data

# 3. The Factory's image: distroless static (CA roots, time zones, /etc/passwd
# with the user nonroot), no shell, no package manager.
FROM gcr.io/distroless/static-debian12:nonroot AS factory
LABEL org.opencontainers.image.source="https://github.com/skin27/aif" \
      org.opencontainers.image.description="AIF, the Agentic Integration Factory: a control plane over DIF runtimes"
COPY --from=go /out/aif /app/aif
COPY --from=web /src/web/build /app/web
# /data is where the database goes; in Kubernetes a volume is mounted over it.
# Owned by the user, so that `docker run` without a volume works too.
COPY --from=go --chown=65532:65532 /out/data /data
# UID and GID 65532: nonroot in distroless, the same as the DIF image.
USER 65532:65532
WORKDIR /data
ENV AIF_WEB_DIR=/app/web \
    AIF_DATA_DIR=/data
EXPOSE 8080
STOPSIGNAL SIGTERM
ENTRYPOINT ["/app/aif", "serve"]

# 4. The DIF runtime, only for its binary.
FROM ${DIF_IMAGE} AS dif

# 5. The standalone image: the Factory, dif, and the two demo integrations
# that compose.yaml seeds on the first start.
FROM factory AS standalone
COPY --from=dif /dif /app/dif
COPY deploy/seed/ticker.dil examples/orders.dil /seed/
ENV AIF_DIF_BIN=/app/dif \
    AIF_ORCHESTRATOR=process

# The default target: the Factory's image.
FROM factory
