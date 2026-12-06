# aif

Agentic Integration Factory (prototype).

AIF is a control plane over a fleet of [DIF](../dif) integration runtimes: a
tile per integration with live counts, canvases to design flows in DIL, versions
and deploys, Trace mode with replay, and an assistant (Claude) that drafts,
diagnoses and proposes changes a person approves. The design and what each
slice decided are in [docs/plan-aif.md](docs/plan-aif.md); the API contract is
[api/openapi.yaml](api/openapi.yaml).

Every way below needs a checkout of DIF next to this repository, at `../dif`
(or set `AIF_DIF_DIR`).

## Run it on Docker Desktop

The quickest way to try it: one container, no Kubernetes. With Docker Desktop
running, from the repository root:

```sh
docker compose up --build
```

Open <http://localhost:8080>. Two demo integrations, `ticker` and `orders`,
are made and played on the first start; their tiles count up.

- The first build takes several minutes; later starts take seconds.
- Stop with `Ctrl+C` (or `docker compose down`). The database stays in the
  volume `aif_aif-data`; `docker compose down -v` removes it too.
- Another port: `AIF_PORT=18081 docker compose up --build`
  (PowerShell: `$env:AIF_PORT='18081'; docker compose up --build`).
- The assistant needs credentials for the Claude API: set `ANTHROPIC_API_KEY`
  in the shell before `docker compose up`. Without them it says it is
  unavailable and the rest works.

Here the Factory runs every integration as a `dif` process inside its own
container (the `process` orchestrator), in open mode: nobody signs in, and it
is reachable from this machine only.

## Run it on Kubernetes (kind, locally)

The setup of the plan: the Factory in a three-node [kind](https://kind.sigs.k8s.io)
cluster, and every integration a Deployment of its own. Needs Docker Desktop
(about 6 GB of memory for it), kind (v0.24 or later, so that NetworkPolicies
are enforced; v0.20 runs it too), and kubectl.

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

Open <http://127.0.0.1:18080>. `cluster-up` creates the cluster, builds both
images, deploys the Factory and keeps a port-forward to it; `cluster-seed` adds
three demo integrations. Run `cluster-up` again after a change to rebuild and
roll out. `scripts/cluster-down` removes the cluster.

[deploy/README.md](deploy/README.md) has the details: the manifests, logs,
the acceptance test of the cluster, the assistant's credentials in the
cluster, and the `oidc` mode for a cluster that other people reach.

## Develop

Needs Go 1.27 and Node 24.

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

`AIF_DIF_BIN` must point at a `dif` built from the current DIF `main`: an
older one fails the workbench tests (`unknown option --mcp-address`).
