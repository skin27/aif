# aif

Agentic Integration Factory (prototype).

AIF is a control plane over a fleet of [DIF](https://github.com/skin27/dif) integration runtimes: a
tile per integration with live counts, canvases to design flows in DIL, versions
and deploys, Trace mode with replay, and an assistant (Claude) that drafts,
diagnoses and proposes changes a person approves. The design and what each
slice decided are in [docs/plan-aif.md](docs/plan-aif.md); the API contract is
[api/openapi.yaml](api/openapi.yaml).

Nothing below needs a checkout, Go or Node: AIF and the DIF runtimes it runs
come as images on ghcr.io, for linux/amd64 and linux/arm64.

| Image | What it is |
|---|---|
| `ghcr.io/skin27/aif-standalone` | The Factory with `dif` beside it: everything in one container (Docker). |
| `ghcr.io/skin27/aif` | The Factory alone, for Kubernetes. |
| `ghcr.io/skin27/dif` | The DIF runtime: the workbench and every integration in Kubernetes. |

Each AIF release names the DIF release it is tested with: AIF 0.4.0 runs
DIF 0.1.0.

## Run it on Docker

The quickest way to try it: one container, no Kubernetes. With Docker Desktop
(or another Docker engine with Compose) running, in an empty folder:

```powershell
Invoke-WebRequest https://github.com/skin27/aif/releases/latest/download/compose.yaml -OutFile compose.yaml
docker compose up
```

```sh
curl -LO https://github.com/skin27/aif/releases/latest/download/compose.yaml
docker compose up
```

Open <http://localhost:8080>. Two demo integrations, `ticker` and `orders`,
are made and played on the first start; their tiles count up. A checkout has
the same `compose.yaml` at its root.

- The first start pulls the images; later starts take seconds.
- Stop with `Ctrl+C` (or `docker compose down`). The database stays in the
  volume `aif_aif-data`; `docker compose down -v` removes it too.
- Another port: `AIF_PORT=18081 docker compose up`
  (PowerShell: `$env:AIF_PORT='18081'; docker compose up`).
- The assistant needs credentials for the Claude API: set `ANTHROPIC_API_KEY`
  in the shell before `docker compose up`. Without them it says it is
  unavailable and the rest works.

Here the Factory runs its workers, the workbench and one `dif run` per
integration, as processes inside its own container (the `process`
orchestrator). It runs in open mode: nobody signs in, and it is reachable
from this machine only.

## Run it on Kubernetes

The setup of the plan: the Factory in a cluster, and every integration a
Deployment of its own. Any cluster with a default StorageClass does: Docker
Desktop's Kubernetes, kind, or a cluster of your own. With kubectl pointed at
it:

```sh
kubectl apply -f https://github.com/skin27/aif/releases/latest/download/aif-open.yaml
openssl rand -hex 32 > token && kubectl -n aif create secret generic aif-workbench-token --from-file=token=token && rm token
kubectl -n aif rollout status deploy/aif-factory --timeout=300s
kubectl -n aif port-forward svc/aif-factory 18080:8080
```

In PowerShell, make the token like this instead of the second line:

```powershell
$b = [byte[]]::new(32); [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); -join ($b | % { $_.ToString('x2') }) | Set-Content -NoNewline token
kubectl -n aif create secret generic aif-workbench-token --from-file=token=token; Remove-Item token
```

Open <http://127.0.0.1:18080>. `aif-open.yaml` makes the namespace `aif`
with the Factory in open mode on its pod's loopback, so only a port-forward
reaches it. For a cluster that other people reach, `aif.yaml` runs it in
`oidc` mode; [deploy/README.md](deploy/README.md) says what it needs.

### The workers

The Factory never runs an integration itself; DIF runtimes do, and the
Factory deploys, watches and drains them:

- **The workbench**, a DIF without flows that validates, tests, traces and
  describes DIL for the Factory over MCP. On Docker it is a process in the
  Factory's container; in Kubernetes the container `workbench` in the
  Factory's pod (image `ghcr.io/skin27/dif`).
- **A runtime per integration** (`dif run` with the integration's document).
  On Docker a process in the Factory's container, from `/app/dif`. In
  Kubernetes the Factory makes a Deployment `aif-<id>` for each, with its
  document in a Secret and a NetworkPolicy, on the image of
  `AIF_RUNTIME_IMAGE` (in the manifest: `ghcr.io/skin27/dif:0.1.0`); change
  that value to run them all on another DIF image. Each runtime keeps its own message history; the Factory stores none.

Nothing else needs starting: deploying an integration in the UI (or the API)
starts its worker, and the Factory stops, scales and replaces workers as the
integration is stopped, scaled or deployed again.

### A local kind cluster from a checkout

`scripts/cluster-up` makes a three-node [kind](https://kind.sigs.k8s.io)
cluster with all of the above and a restarting port-forward. Needs Docker
Desktop (about 6 GB of memory for it), kind (v0.24 or later, so that
NetworkPolicies are enforced; v0.20 runs it too), and kubectl.

Windows (PowerShell):

```powershell
powershell -ExecutionPolicy Bypass -File scripts\cluster-up.ps1
```

```powershell
powershell -ExecutionPolicy Bypass -File scripts\cluster-seed.ps1
```

macOS and Linux:

```sh
scripts/cluster-up.sh && scripts/cluster-seed.sh
```

Open <http://127.0.0.1:18080>. `cluster-up` creates the cluster, deploys the
Factory on the released images and keeps a port-forward to it; `cluster-seed`
adds three demo integrations. `scripts/cluster-down` removes the cluster.
[deploy/README.md](deploy/README.md) has the details: the manifests, logs,
the acceptance test of the cluster, the assistant's credentials in the
cluster, and the `oidc` mode.

## Develop

Needs Go 1.27 and Node 24, and a checkout of DIF next to this repository, at
`../dif` (or set `AIF_DIF_DIR`).

The images from source: `docker compose -f compose.yaml -f compose.dev.yaml up --build`
runs the Docker setup on images built from this checkout and DIF's (the first
build takes several minutes), and `cluster-up -Dev` (PowerShell) or
`AIF_DEV=1 scripts/cluster-up.sh` builds `aif:dev` and `dif:dev`, loads them
into kind and rolls the Factory onto them; run it again after a change.

The Factory as a process, without Docker:

```sh
# The Factory, on http://127.0.0.1:8080, with the web UI built once
cd web && npm ci && npm run build && cd ..
go run ./cmd/aif serve --dif-bin ../dif/dif --web-dir web/build --seed orders=examples/orders.dil
```

Build `dif` from the DIF checkout first (`go build -o dif ./cmd/dif` there;
`dif.exe` on Windows). For the UI with live reload, `npm run dev` in `web/`
proxies to that Factory; `npm run dev:mock` runs it against a mock instead.

Checks:

```sh
gofmt -l cmd internal e2e && go vet ./...
AIF_DIF_BIN=../dif/dif go test -count=1 ./...
AIF_DIF_BIN=../dif/dif go test -tags e2e -count=1 ./e2e/
cd web && npm run check && npm test && npm run e2e
```

`AIF_DIF_BIN` must point at a `dif` of DIF 0.1.0 or later (a release
binary will do) or built from the current DIF `main`: an older one fails the
workbench tests (`unknown option --mcp-address`).

### Releasing

A tag `v*` runs [.github/workflows/release.yml](.github/workflows/release.yml):
the checks of [ci.yml](.github/workflows/ci.yml), the images
`ghcr.io/skin27/aif` and `ghcr.io/skin27/aif-standalone` for linux/amd64 and
linux/arm64, and a GitHub release with `compose.yaml`, `aif-open.yaml` and
`aif.yaml`. The version is written in three places, which the workflow
checks against the tag before it publishes anything:

- `compose.yaml`: the default of `AIF_VERSION`;
- `deploy/k8s/factory.yaml`: the image of the container `aif`;
- the DIF release it runs, `ARG DIF_IMAGE` in the `Dockerfile`, which
  `deploy/k8s/factory.yaml` names twice (the workbench and
  `AIF_RUNTIME_IMAGE`); release DIF first.

Then `go test ./cmd/aif -run Overlay -update` writes the golden rendering
again, and `git tag v<version> && git push origin v<version>` releases.
