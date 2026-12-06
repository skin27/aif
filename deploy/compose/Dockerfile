# syntax=docker/dockerfile:1

# aif-standalone:dev, the image of compose.yaml: the Factory (aif:dev, from
# the Dockerfile at the repository root) with a DIF binary beside it, so that
# one container runs everything with the process orchestrator: the Factory,
# its workbench, and one `dif run` process per integration.
#
# Build it through Docker Compose, which gives the two named contexts:
#
#   factory   the image aif:dev (compose builds it first)
#   dif-src   the DIF checkout (AIF_DIF_DIR, default ../dif)
#
# The DIF build is that of deploy/dif/Dockerfile (same toolchain, same flags,
# same source directories); keep the two in step. Only the directories named
# below are copied from the checkout.
#
# Pin the base images by digest before production.

ARG GO_VERSION=1.27.1

FROM golang:${GO_VERSION}-bookworm AS dif
WORKDIR /src
COPY --from=dif-src go.mod go.sum ./
RUN go mod download
COPY --from=dif-src api ./api
COPY --from=dif-src cli ./cli
COPY --from=dif-src cmd ./cmd
COPY --from=dif-src engine ./engine
COPY --from=dif-src flows ./flows
COPY --from=dif-src internal ./internal
COPY --from=dif-src keystore ./keystore
COPY --from=dif-src message ./message
COPY --from=dif-src steps ./steps
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dif ./cmd/dif

FROM factory
COPY --from=dif /out/dif /app/dif
ENV AIF_DIF_BIN=/app/dif \
    AIF_ORCHESTRATOR=process
