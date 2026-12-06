# syntax=docker/dockerfile:1

# aif:dev, the Factory: the aif binary and the built web UI in a minimal,
# non-root image. Build from the repository root:
#
#   docker build -t aif:dev .
#
# The entrypoint is `aif serve`; every option comes from the arguments and the
# environment the Kubernetes manifest (deploy/k8s/factory.yaml) gives it.
#
# The base images are pinned by tag only. Pin each by digest (FROM image@sha256:...)
# before this image is used in production, so that a rebuild cannot pick up a
# different base.

ARG GO_VERSION=1.27.1
ARG NODE_VERSION=24

# 1. The web UI: a static single-page app (SvelteKit with adapter-static).
FROM node:${NODE_VERSION}-bookworm-slim AS web
WORKDIR /src/web
# The lock file first, so that the dependency layer is cached until it changes.
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. The Factory: one static Go binary (pure Go, SQLite included), no cgo.
FROM golang:${GO_VERSION}-bookworm AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/aif ./cmd/aif \
    && mkdir -p /out/data

# 3. The image: distroless static (CA roots, time zones, /etc/passwd with the
# user nonroot), no shell, no package manager.
FROM gcr.io/distroless/static-debian12:nonroot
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
