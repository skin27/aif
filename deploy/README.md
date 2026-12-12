# AIF in Kubernetes

The Factory in a local kind cluster, with every integration as a Deployment
of its own: the setup of slice 4 and its demo.

For any other cluster, the release has these manifests rendered:
`aif-open.yaml` (`kind/open/`, open mode) and `aif.yaml` (`k8s/`, oidc mode).
The README's "Run it on Kubernetes" applies `aif-open.yaml` to a cluster in
four commands; everything below about the manifests holds for them too.

## From a clean machine

You need:

- **Docker**, running: Docker Desktop on Windows and macOS. Give it about
  6 GB of memory; the cluster has three nodes.
- **kind** v0.24.0 or later (`kind version`). Older releases create the
  cluster too, but do not enforce NetworkPolicies, and may fail to load
  images from Docker Desktop's containerd image store.
- **kubectl**, of about the cluster's Kubernetes version.
- **A checkout of DIF** next to this repository, at `../dif` (or anywhere,
  with `AIF_DIF_DIR`), only to build the images from source (`-Dev`, below).
- **PowerShell** 5.1 or later on Windows, or a POSIX shell with **curl**
  elsewhere. Every script comes in both: `scripts/<name>.ps1` and
  `scripts/<name>.sh`.
- **Go** and network access to the Go module proxy, only for the acceptance
  test. The nodes pull the released images from ghcr.io. Images built from
  source are built inside Docker; they need network access to Docker Hub,
  gcr.io, the npm registry and the Go module proxy.

Then, from the repository root. Windows PowerShell's default execution
policy refuses to run scripts, so run them through `-ExecutionPolicy Bypass`
(which applies to that one run only):

```powershell
powershell -ExecutionPolicy Bypass -File scripts\cluster-up.ps1     # cluster, Factory; forwards http://127.0.0.1:18080
powershell -ExecutionPolicy Bypass -File scripts\cluster-seed.ps1   # the three demo integrations, running
start http://127.0.0.1:18080
```

```sh
scripts/cluster-up.sh
scripts/cluster-seed.sh
```

The first `cluster-up` takes a few minutes (nodes, and pulling the released
images `ghcr.io/skin27/aif` and `ghcr.io/skin27/dif`); later runs apply the
manifests again. To run images built from this checkout and the DIF checkout
instead, add `-Dev` (PowerShell) or `AIF_DEV=1` (sh): it builds `aif:dev` and
`dif:dev`, loads them into kind and applies `kind/dev/`; run it again after a
change to rebuild and roll the Factory onto them. `-SkipBuild` /
`AIF_SKIP_BUILD=1` applies `kind/dev/` with the images already loaded. To
remove everything:
`scripts/cluster-down` (the cluster, its volumes and every integration in
it; the images stay in Docker).

The scripts name the context `kind-aif` in every kubectl call, and so do the
commands below. Note that `kind create cluster` also makes `kind-aif` your
current kubectl context, and `kind delete cluster` removes it, leaving no
current context.

### The acceptance test

With the cluster up and seeded or not (the test seeds what is missing):

```sh
AIF_CLUSTER_URL=http://127.0.0.1:18080 go test -tags cluster -count=1 -v -timeout 30m ./e2e/cluster/
```

```powershell
$env:AIF_CLUSTER_URL = 'http://127.0.0.1:18080'; go test -tags cluster -count=1 -v -timeout 30m ./e2e/cluster/
```

It plays the demo against the cluster: three integrations are three
Deployments; the receiver scaled to three pods, messages sent to each pod
directly, and the tile's count rising by exactly their sum; a pod deleted,
replaced, with no count going down; a version that cannot start, reverted,
with the reason; the Factory's pod deleted while the runtimes count on, and
the Factory back with the same fleet and totals; the timer refusing a second
replica (409, `singleton`). It uses kubectl, with the context
`AIF_CLUSTER_CONTEXT` (default `kind-aif`, never the current one: it deletes
pods) and the namespace `AIF_NAMESPACE` (default `aif`). It needs the
restarting forward of `cluster-up`, since it deletes the pod a plain
`kubectl port-forward` would be bound to.

## The pieces

| Piece | What it is |
|---|---|
| `../Dockerfile` | `ghcr.io/skin27/aif` (target `factory`, the default; `aif:dev` from source): the web UI built with Node, the Factory built as a static Go binary, in distroless static as UID 65532, the UI at `/app/web`. Entrypoint `aif serve`; the manifest gives the options. Target `standalone` is `ghcr.io/skin27/aif-standalone`, the same with `dif`, for `../compose.yaml`. Both build for linux/amd64 and linux/arm64. |
| DIF's `Dockerfile` | `ghcr.io/skin27/dif` (`dif:dev` from source, built from the DIF checkout as context): the DIF runtime of the workbench and of every integration. |
| `kind/cluster.yaml` | The cluster `aif`: one control plane, two workers, so that the pods of a scaled integration can land on different nodes. |
| `k8s/` | The Factory in `oidc` mode, for a cluster people reach: `kubectl apply -k deploy/k8s`, with the issuer's configuration (see Living with it). |
| `kind/open/` | The overlay of `k8s/` that `cluster-up` applies (`kubectl --context kind-aif apply -k deploy/kind/open`): the Factory in open mode on its pod's loopback, with exec probes (`aif probe`). The release's `aif-open.yaml` is its rendering. |
| `kind/dev/` | The overlay of `kind/open/` that `cluster-up -Dev` applies: the images `aif:dev` and `dif:dev` (also as `AIF_RUNTIME_IMAGE`) in place of the released ones. |
| `k8s/namespace.yaml` | The namespace `aif`, with Pod Security Admission at `restricted`: the Factory's pod and every runtime pod must run as non-root, without privilege escalation, with all capabilities dropped. |
| `k8s/rbac.yaml` | The ServiceAccount `aif-factory` and its Role, in the namespace only: Deployments, pods (read only), the pod proxy, Secrets, NetworkPolicies, events. |
| `k8s/pvc.yaml` | 1 GiB for the Factory's SQLite database at `/data`. |
| `k8s/factory.yaml` | The Factory's Deployment: one replica, `Recreate`; the container `aif` (the kubernetes orchestrator, the runtime image `ghcr.io/skin27/dif:<release>`, the workbench at `http://127.0.0.1:8090/mcp`) and the container `workbench` (DIF, sandboxed, MCP on loopback, and without the ServiceAccount's token: an empty directory covers its mount path). Both read the MCP token from the Secret `aif-workbench-token`. |
| `k8s/service.yaml` | The ClusterIP Service `aif-factory`, port 8080: what the port-forward goes to. |
| `k8s/networkpolicy.yaml` | No ingress to the Factory's pod from any pod: nothing in the cluster needs its API. A port-forward and the kubelet's probes are not pod traffic and still reach it. |
| `seed/` | Two of the three demo integrations; the third is `examples/orders.dil`. |
| `../scripts/cluster-up` | Creates the cluster, makes the workbench token, applies `kind/open/` (or with `-Dev` builds and loads both images and applies `kind/dev/`), waits for the Factory, starts the forward. |
| `../scripts/cluster-forward` | The forward to `127.0.0.1:18080`, which starts `kubectl port-forward` again whenever the Factory's pod is replaced. `cluster-up` runs it in the background and keeps its process id in `aif-cluster-forward.pid` in the temporary directory; the forward removes that file when it ends, and the scripts stop a process only when its command line names the forward. Its log is next to it, kept under 1 MiB (the one before is `.1`). |
| `../scripts/cluster-seed` | Creates and plays the demo integrations through the API. |
| `../scripts/cluster-down` | Stops the forward, deletes the cluster. |
| `../e2e/cluster/` | The acceptance test (build tag `cluster`). |

The demo integrations:

| Id | Source | Class |
|---|---|---|
| `ticker` | `seed/ticker.dil`: a timer, twice a second | singleton |
| `receiver` | `seed/receiver.dil`: an AS2 listener on plain HTTP, port 9002 | scalable; it idles, since nothing reaches it but a port-forward |
| `orders` | `examples/orders.dil`: four flows fed by a timer | singleton |

What the Factory makes for each integration (a Deployment `aif-<id>`, an
immutable Secret `aif-<id>-v<version>` per version, a NetworkPolicy
`aif-<id>`) is not in these manifests: the Factory renders and applies it,
and finds it again by its labels (`aif.dev/managed-by: aif`).

## Living with it

- **Logs:** `kubectl --context kind-aif -n aif logs deploy/aif-factory -c
  aif` (or `-c workbench`); a runtime: `kubectl --context kind-aif -n aif
  logs deploy/aif-<id>`. Why a pod does not start: `kubectl --context
  kind-aif -n aif get events --sort-by=.lastTimestamp`.
- **A new DIF:** a new release of the manifests names a new
  `ghcr.io/skin27/dif` tag; runtime pods that run keep the image they started
  with until they are replaced: by a deploy, a scale up, or `kubectl
  --context kind-aif -n aif rollout restart deploy/aif-<id>`. The same holds
  for `cluster-up -Dev`, which rebuilds and loads `dif:dev` under the same
  tag. The workbench is in the Factory's pod and is restarted with it.
- **The workbench token** is made once and kept. To change it: `kubectl
  --context kind-aif -n aif delete secret aif-workbench-token`, then
  `cluster-up` again.
- **Open mode in kind, oidc mode elsewhere (slice 6).** `scripts/cluster-up`
  applies `kind/open`, an overlay of `k8s/`: the Factory listens on its
  pod's loopback only (`--addr=127.0.0.1:8080`, no `--allow-remote`), in
  open mode, so nobody signs in and every request is the user `local` with
  every role, as before slice 6. Only `kubectl port-forward` reaches it (a
  forward connects to the pod's loopback); no pod and no Service does. The
  kubelet's `httpGet` probes aim at the pod's IP, so the overlay's probes run
  `aif probe http://127.0.0.1:8080/api/health` in the container instead. The
  acceptance test runs against it without credentials. Render it with
  `kubectl kustomize deploy/kind/open`; `cmd/aif/testdata/kind-open.golden.yaml`
  is that rendering, which `go test ./cmd/aif` checks (`-update` writes it
  again).

  `k8s/` itself listens beyond loopback (`--allow-remote`), which the
  Factory does only with an OpenID Connect issuer: it runs in `oidc` mode,
  and does not start without one (its references to the issuer's
  configuration are optional only so that the overlay runs without them).
  Before `kubectl apply -k deploy/k8s`, register a client at your issuer with
  the redirect URI `<public URL>/auth/callback` and a groups claim in its ID
  token, then make the ConfigMap and, for a confidential client, the Secret
  the Deployment reads:

  ```sh
  kubectl -n aif create configmap aif-oidc     --from-literal=issuer=https://id.example/realms/aif     --from-literal=client-id=aif     --from-literal=public-url=https://aif.example
  kubectl -n aif create secret generic aif-oidc-client --from-file=client-secret=<file>
  ```

  A public client has no secret: leave the Secret out. The groups that give
  each role are the `--oidc-role` arguments in `k8s/factory.yaml`
  (`aif-viewers`, `aif-operators`, `aif-approvers`, `aif-admins`); change
  them to your issuer's. The claim is `groups` (`--oidc-roles-claim` to
  change it). Scripts and the MCP endpoint (`/mcp`) use personal access
  tokens, which a signed-in user makes in the UI.
- **The assistant** needs credentials for the Claude API. Without them it
  says it is unavailable and the rest works. To give them, make a Secret
  (`kubectl --context kind-aif -n aif create secret generic aif-anthropic
  --from-file=api-key=<file>`) and uncomment `ANTHROPIC_API_KEY` in
  `k8s/factory.yaml`.
- **The forward** stops by itself when the cluster is deleted. Another port:
  `cluster-up -Port 18081` (PowerShell) or `AIF_PORT=18081` (sh).

## Known limits

- **No Ingress and no TLS.** In kind the Factory is reached through a
  port-forward only, on its pod's loopback, in open mode; its NetworkPolicy
  admits no pod. With `k8s/` itself (oidc mode), put TLS in front, with an
  https `public-url`, so that the session cookie is Secure, and a rule in
  the NetworkPolicy for the Ingress controller.
- **No inbound Services for integrations yet.** A listener in an integration
  (`https`, `rest`, `as2`, ...) is reachable only through a port-forward to
  one of its pods.
- **No HTTPS listeners in integrations yet.** DIF's `https` and `rest`
  sources need a server identity (a PKCS#12 keystore and its password), and
  an integration's Secret holds only its document and `service.json`. A
  runtime with such a source exits at startup (which the acceptance test uses
  for its version that cannot start). That is why the demo's listener is an
  AS2 source, which serves plain HTTP without an identity.
- **NetworkPolicies need a plugin that enforces them** (kindnet from kind
  v0.24.0, Calico, Cilium, ...). Where one is enforced, each integration's
  monitor port admits the Factory's pods only, which also shuts out the API
  server's pod proxy: a Factory that runs outside the cluster with
  `--monitor-access proxy` cannot poll runtimes whose policy is enforced.
- **One Factory.** SQLite on a ReadWriteOnce volume: one replica, replaced
  with `Recreate`. While it is away the integrations run and count on, and
  the UI and API are away.
- **Base images are pinned by tag, not by digest.** Pin them before
  production (the Dockerfiles say where).
- **The workbench is a plain second container**, not a native sidecar, so
  that the manifest works on Kubernetes older than 1.29; it has no probes,
  since it listens on loopback only.
