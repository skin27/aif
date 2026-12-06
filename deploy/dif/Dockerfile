# syntax=docker/dockerfile:1

# dif:dev, the DIF runtime, built from a checkout of DIF (../dif) with this
# file instead of DIF's own Dockerfile:
#
#   docker build -t dif:dev -f deploy/dif/Dockerfile ../dif
#
# Why not DIF's own: at DIF's commit 7a8e705 its Dockerfile copies go.mod but
# not go.sum, and not the directory internal/, which the package api imports;
# and its .dockerignore leaves out every *.p12 and *.key, also the two dummy
# files internal/sanitize embeds. `go build` fails in it. This file is that
# Dockerfile with go.sum and internal/ added: the same toolchain, the same
# static binary, the same final image (scratch, CA roots, UID 65532, /data,
# entrypoint /dif). When DIF's own builds again, the cluster scripts can use
# it instead (AIF_DIF_DOCKERFILE).
#
# Dockerfile.dockerignore next to this file replaces the .dockerignore of the
# context (BuildKit): it is DIF's list plus .claude, whose worktrees would
# otherwise be sent with the context, and minus the two embedded dummy files.
#
# Pin the base images by digest before production.

ARG GO_VERSION=1.27.1
FROM golang:${GO_VERSION}-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api ./api
COPY cli ./cli
COPY cmd ./cmd
COPY engine ./engine
COPY flows ./flows
COPY internal ./internal
COPY keystore ./keystore
COPY message ./message
COPY steps ./steps
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dif ./cmd/dif

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/dif /dif
USER 65532:65532
WORKDIR /data
STOPSIGNAL SIGTERM
ENTRYPOINT ["/dif"]
CMD ["run"]
