# Plan: AIF, the Agentic Integration Factory

Status: all six slices are merged (2026-12-05 and 2026-12-06), with the
recommended decisions of section 9; each slice's "what was decided" records
where it differs from this plan. Slice 4's cluster acceptance passed on
2026-12-06, once Docker ran (see slice 4). Slice 6 was merged before slice 5. Slice 5 needed DIF's R1 and R2,
built in DIF under its own approved plan (`docs/plan-aif-trace.md` in DIF)
and merged into DIF's local `main`, not pushed.

AIF is a control plane (the Factory: web UI, AI agent, Kubernetes lifecycle,
aggregation) over a data plane of Go integration runtimes. The runtime already
exists: it is DIF, in the sibling repository `../dif`. This plan is written
against what DIF does today, read from its `README.md`, `docs/gateway.md`,
`docs/mcp.md`, `docs/message-history.md` and `deploy/`. Where AIF needs
something DIF does not have, it is listed as a runtime change (section 3.4),
not assumed.

## 1. What already exists in the runtime

| AIF needs | DIF today | Where |
|---|---|---|
| Run a DIL program as a service | `dif run --dir/--file/--config`, static binary, non-root image, probes | `deploy/README.md` |
| Receive deployments over HTTP | Gateway mode: install one flow per call, per-flow start/stop/pause/resume | `docs/gateway.md` |
| Live counts per flow | `/status` (`flows[]`: state, completed, failed, in flight; `active`, `queued`) and `/metrics` (Prometheus) on the monitor port | README "Foreground service" |
| Errors | `/errors?flow=&last=` | README |
| Provenance | Message history: every step is a state transition with what it changed, on disk, bounded by size and age, with snapshots every 32 changes | `docs/message-history.md` |
| Per-step latency and volume | `/analytics?by=flow\|step\|hour\|field` (p50, p95, p99, error classes), projected from the history | same |
| Replay, with an edited message | `POST /replay` on the monitor port behind `DIF_REPLAY_TOKEN`: by message, state or selection; `from`, `after`, `set`, `unset`, `body`, `dryRun` | README "Replay and resume" |
| Agent tools | MCP at `POST /mcp` (stateless Streamable HTTP, bearer token): catalog, validate, describe, diagram, test, trace, convert; runtime status, errors, history; in gateway mode install, control, uninstall | `docs/mcp.md` |
| Capability policy | `--sandbox` and `--allow-*`: an install or a start is refused when the program asks for more than granted | README "Capabilities and permissions" |

What DIF does not have, and AIF has to work around or add:

1. **No payload over HTTP.** `/history` and the MCP `dif_history` tool return
   transitions, never bodies or header values. Only `dif history`, which reads
   the files, shows a message. Trace mode needs this (R1).
2. **No cursor on `/history`.** It takes `last` and `since`. A live tail needs
   a position (R2). The reader has one in Go (`Scan`), not over HTTP.
3. **Counts are per process and start at zero** on a restart or a new install.
4. **Gateway installs are one flow per document**, and flows of separate
   installs are separate programs: a `service` call cannot cross them.
5. **Timer, cron and polling sources are not safe with more than one
   replica**, and a history or channel directory has one owning process.
6. **The history keeps payloads as they are**, credentials included; there is
   no list of keys to leave out.
7. **No per-step counters** outside the history analytics.

## 2. System topology and communication

```
 Browser (Svelte 5 SPA)
    │  REST (commands, queries)      SSE /api/events (fleet deltas)
    │  POST chat message -> SSE stream of agent events
    ▼
 ┌──────────────────────── AIF Factory (one Go binary) ────────────────────────┐
 │ api        REST, SSE hub, static UI          agent     loop, tools, approvals │
 │ fleet      discovery, poller, rollups        trace     query router, replay   │
 │ dil        versions, graph model, diff       store     SQLite (interface)     │
 │ orchestrator   interface: process | kubernetes                                │
 └───────┬───────────────────────┬──────────────────────────┬───────────────────┘
         │ client-go             │ HTTP pull, per pod        │ MCP (HTTP POST)
         │ apply, watch          │ :9090 monitor             │ :8090
         ▼                       ▼                           ▼
   Kubernetes API        Integration runtimes         Workbench runtime
   Deployments,          (dif, file mode, one         (dif without flows,
   Secrets, Pods         Deployment per integration)   --sandbox: validate,
                                                       test, trace, catalog)
                                 ▲
         LLM API  ◄── agent ─────┘ (tools only; never a direct path to a runtime)
```

| Path | Protocol | Why |
|---|---|---|
| Browser to Factory, commands and queries | REST, JSON, described in `api/openapi.yaml` | Ordinary request and answer; the contract file is what frontend and backend subagents build against |
| Factory to browser, live state | One SSE stream per tab (`/api/events`) | One direction, reconnects by itself, passes every proxy and ingress. Commands stay POSTs, so WebSockets buy nothing |
| Chat | `POST /api/chat/sessions/{id}/messages` answers an SSE stream: text deltas, tool calls, UI directives, approval requests | Same transport as above; one stream per turn |
| Factory to runtimes | HTTP pull on the monitor port of each pod; MCP on the workbench | It is what DIF serves. No broker to run, no dependency added to a runtime that is standard library first |
| Factory to Kubernetes | client-go: server-side apply, informers on Deployments, Pods and Events | Watches give discovery and rollout state without polling the API |
| Agent to LLM | Messages API with tool use, from the Factory | The tools need in-cluster access and a server-side approval gate |

Not used, on purpose: NATS or gRPC between Factory and runtimes (a second
system to operate for what a 2-second pull does), WebSockets, and a path from
the browser to a runtime (runtime ports have no TLS and no CORS; everything is
proxied and authorised by the Factory).

**The rule that keeps the planes apart:** a running integration never needs the
Factory. Pods boot from what Kubernetes holds. The Factory can be down, be
upgraded or lose its database without a message being lost; it then shows
stale tiles, nothing more. Slice 4 tests exactly this.

## 3. Kubernetes orchestration

### 3.1 How an integration maps to resources

One integration is one DIF program in **file mode**, deployed as immutable
versions. Version 7 of integration `orders`:

| Resource | Content |
|---|---|
| Secret `aif-orders-v7`, immutable | `integration.dil` (and the documents it imports) and `service.json`: `files`, `channels.directory`, `channels.history`, `permissions`. A Secret, not a ConfigMap, because flow documents hold option values |
| Secret `aif-orders-tokens` | The replay token and the inspect token (R1), generated by the Factory, mounted as files and named by the `_FILE` variables |
| Deployment `aif-orders` | The `dif` image, `run --config /etc/dif/service.json --monitor-address 0.0.0.0:9090`, probes on `/startupz`, `/readyz`, `/livez`, restricted security context as in `dif/deploy/kubernetes.yaml`, an `emptyDir` with a size limit at `channels.directory` |
| StatefulSet instead of the Deployment | Only for an integration marked durable (durable queues, `resume: true`, history that must survive a pod): one volume claim per pod |
| Service `aif-orders` | Only when the program has an inbound listener (an `https`, `rest`, `restopenapi` or `as2` source) |
| NetworkPolicy | Port 9090 from the Factory (and Prometheus, if any) only |

Labels `aif.dev/integration`, `aif.dev/version` and `aif.dev/managed-by` on
everything; the Factory finds its fleet by label, never by a list it keeps.

| Action | What happens |
|---|---|
| Deploy a version | Validate on the workbench, create the versioned Secret, apply the Deployment with the new Secret name, watch the rollout |
| A rollout that fails | The new pod exits 1 at startup (DIF fails fast). With a rolling update the old pods keep running. With `Recreate` the Factory reverts to the last good version on its own and reports why |
| Stop | Scale to 0. SIGTERM drains within `--shutdown-timeout` |
| Play | Scale back to the desired replicas |
| Scale | Patch `replicas`, inside the bounds of the integration |
| Roll back | Point the Deployment at an older Secret |

### 3.2 Why file mode and not gateway pushes

Gateway mode is what "receive DIL deployments" suggests, and it gives per-flow
pause and a synchronous install report. It makes every pod a pet: its flows
live in the process or in an install directory with one owner, so every
restart and every scale-out needs the Factory to push again, to each pod
address, in a race with the scheduler. It also splits an integration into
separate programs (point 4 above).

File mode makes pods identical and self-sufficient, validates and starts the
whole integration behind one activation barrier, makes scaling a number, and
gives versions, rollback and `kubectl rollout` for free. The price: a change
is a rollout of seconds instead of an install of milliseconds, there is no
per-flow pause, and Play/Stop is replicas. The interactive loop does not pay
that price, because drafts are validated, tested and traced on the workbench
before anything is deployed.

### 3.3 Scaling, discovery and aggregation

- **Scalability class.** At deploy time the Factory reads the source steps of
  the program (`dif_describe`). A source that fires or polls by itself
  (`timer`, `quartz`, `repeater`, `counter`, `file`, `ftp`, `ftps`, `sftp`,
  `smb`, `imaps`, `googledrive`) makes it `singleton`: at most one replica,
  strategy `Recreate`. A program whose outside sources are all listeners
  (`https`, `rest`, `restopenapi`, `as2`) is `scalable`: rolling updates,
  replicas within min and max. The scale tool and the UI refuse what
  the class forbids. In-memory queues and flow links are process-local, so the
  flows of one integration always scale together, as one pod.
- **Discovery.** Informers on Pods with the AIF labels: ready pod addresses,
  restarts and events arrive as watch events.
- **Polling.** `/status` of every ready pod, directly by pod address (a Service
  would load-balance), from a bounded worker pool with jitter. 2 seconds for
  integrations that are on someone's screen, 15 seconds for the rest.
- **Counters.** Per pod and flow the poller keeps the last counts and adds
  deltas to a rollup; a count that went down is a restart, and the new value is
  the delta. Tiles read the rollup, so numbers survive pods, rollouts and
  Stop. In flight is a gauge: the sum over ready pods.
- **What a tile counts.** Processed and Failed are the sums over the *entry
  flows* of the integration, those whose source is not internal (`queue`,
  `topic`, `flowlink`, `subscribe`, `service`, `reply`, `event`). Summing every
  flow would count a message once per flow it crosses. `/status` also groups
  flows by integration (`groups`), which the poller uses to check its own sums.
- **Autoscaling (slice 6).** A loop in the Factory, on in flight and queue
  depth per pod, with bounds and a cooldown. The Factory already has the
  numbers, and DIF's CPU load fields are always 0. HPA on CPU stays possible
  for whoever prefers it; never both on one integration.

No CRD and no operator in this plan. With one writer, the Deployment
controller is the reconciler and a second one adds nothing. The seam is the
`Orchestrator` interface; an `Integration` CRD becomes worth it when a second
writer appears (GitOps, `kubectl`).

### 3.4 Runtime changes (in `../dif`, under its own rules)

DIF's `CLAUDE.md` asks for a plan and an approval for a change of a public
contract, and for no new dependency. Each of these is a small plan of its own
in that repository.

| | Change | Needed by | Notes |
|---|---|---|---|
| R1 | Read a message at a state over HTTP: its headers and body, and the timeline of an execution with the state ids. Behind a bearer token of its own (`DIF_INSPECT_TOKEN`); without it the routes do not exist, as with `/replay` | Slice 5 | Built on `Reader.Message` and `Reader.Timeline`. Input of a step is the message at the parent state, output the message at its own state. Capped answer size; credential headers masked as `dif history` does in text |
| R2 | `/history?after=<cursor>` answering `next` | Slice 5, live tail | `Reader.Scan` already returns the cursor |
| R3 | `until` on a replay: stop after a step | Later, optional | Until then a step is tested in isolation with `dif_trace` in the workbench |
| R4 | Record policy: failures only, a sample, keys to leave out | Slice 6 | Today: all flows or marked flows |

R1 reverses a stance of the monitor port ("never a body"). If that is not
wanted there, the same routes go on a listener of their own.

## 4. Data and provenance

### 4.1 The four levels

| Level | In DIF | In AIF | Identity |
|---|---|---|---|
| Function | A processor of the step catalog (`xslt`, `https`, `split`, ...) with its option schema, fixed by the runtime image; and the declarations of a document: `dil.core.functions.function` (typed, pure) and `dil.core.processors.processor` (a reusable action, or a step of several steps) | Read-only catalog, cached per image digest; shown on a step and in the sidebar | `<name>:<kind>` at an image digest, or `<namespace>:<name>` in a document |
| Step | A `step` of a flow: a URI whose scheme selects the function, options, links | Node of the flow canvas | `<flowId>/<stepId>` |
| Flow | A `flow`: steps connected by link ids, error handlers | Node of the integration canvas, and a canvas of its own | `<flowId>` |
| Integration | An `integration`: flows, connected by queues, topics, flow links and service calls | Tile; unit of versioning, deployment and scaling | `<integrationId>@<version>` |

One address reaches anything: `orders@7/flow/intake/step/validate`. Routes,
notes, stats, traces and agent tool arguments all use it.

The stored source of a version is DIL text (`.dil`): it is the form people
and models read, and it diffs well. The Factory never parses DIL itself. The
workbench converts it to canonical DIL JSON (`dif_convert`), and the graph the
canvas shows is derived from that JSON: steps and link ids inside a flow,
channel names between flows.

### 4.2 Factory database

SQLite (`modernc.org/sqlite`, WAL) on a volume, one Factory replica, behind a
`Store` interface. It is the cleanest fit while there is one replica, and the
Factory can afford to be a single replica because the data plane does not
depend on it. Postgres is the second implementation of the same interface
when the Factory itself must be highly available (slice 6, optional).

| Table | Holds |
|---|---|
| `integration` | id, name, labels, desired state, desired replicas, min and max, scalability class, placement, trace profile |
| `version` | Immutable: number, DIL text, canonical JSON, SHA-256, parent, author (a user or an agent session), message, validation report, capability manifest, canvas layout |
| `deployment` | Which version went out when, by whom, through which change request, with what result |
| `change_request` | A proposed mutation: kind, payload, payload hash, status, who asked, who decided |
| `note` | Markdown on an address (integration, flow or step), human or AI |
| `chat_session`, `chat_message` | Conversations, with their tool calls |
| `stat_rollup`, `counter_checkpoint` | Per integration and flow, one row per minute; last counts seen per pod |
| `audit_log` | Every mutation and every payload view |

What is deliberately not in it: what runs (Kubernetes and the runtimes say),
runtime tokens (Kubernetes Secrets), and message payloads.

### 4.3 Provenance without bloat

**The runtime is the provenance store. The Factory is a query router.**

- Capture is DIF's message history: per step what changed, not a copy of the
  message, with a snapshot at the start of an execution and every 32 changes.
  It is written through a buffer to disk, bounded by `maxBytes` and
  `retention`, and a value above `maxValueBytes` is recorded as omitted. Memory
  holds a write buffer, not messages. A flow that is not recorded pays nothing.
- Each pod keeps its own history in its `emptyDir`: a bounded ring on disk
  that dies with the pod. Durable integrations keep it on their volume.
- A trace query fans out to the pods of the integration (`/history`, filtered,
  capped), and the Factory merges by time. A message and its whole execution
  are on one pod, because channels are process-local. A trace reference is
  therefore `(integration, pod, state id)`.
- A payload is fetched only when someone opens a node, from the pod that has
  it (R1), streamed through the Factory, never stored there.
- Numbers for the sidebar come from `/analytics`, which holds counts and
  durations and never a value.

The Factory keeps no index of transitions. At 1,000 messages a second through
six steps that would be 6,000 rows a second into SQLite, and it would
duplicate the largest data set in the system.

**Trace profile per integration**, rendered into `service.json`:

| Profile | History | For |
|---|---|---|
| `off` | none | Hot paths where nothing is inspected |
| `marked` | only flows with `history: true` | Default for high volume |
| `all` | every flow, 512 MiB, 24 h, `maxValueBytes` 256 KiB | Default for a new integration |

**The bottleneck to expect.** The window a pod can show is roughly `maxBytes`
divided by (messages per second times bytes recorded per execution), and every
step that replaces the body records the new body. A flow that rewrites a 2 KB
body three times at 100 messages a second fills 512 MiB in well under an hour.
This is an estimate; slice 5 measures it with DIF's own benchmark flows and
shows the real window in the UI. The levers are the profile, `maxValueBytes`
(an omitted body cannot be replayed), and R4. The `emptyDir` size limit must
stay above `maxBytes` plus the channel journal, or the kubelet evicts the pod.

Other limits that reach the UI: a replay request reads the retained history
once (slow on a large one), a search on a key that is not in `indexKeys`
scans, and a pod that is gone took its traces with it. Each shows as a state
in Trace mode (expired, omitted, searching), not as an error.

**Payloads are sensitive.** The history holds inbound `Authorization` headers.
So: the inspect token is per integration, payload views are a permission of
their own and are audited, and the agent sees no payload unless the user
shares one (section 6).

## 5. Frontend: Svelte 5 and Svelte Flow

A SvelteKit single-page app (static adapter), embedded in the Factory binary
for release and served by Vite with a proxy in development. Types and the API
client are generated from `api/openapi.yaml`. The subagent that builds a
canvas reads the documentation of the installed Svelte Flow version first;
this plan names no API of it.

**State** is a handful of classes with runes in `.svelte.ts` modules, one
owner per kind of state, no global store library:

| Store | Owns | Fed by |
|---|---|---|
| `FleetStore` | Tiles: state, replicas, counts, rates | `/api/events`: a snapshot on connect, then one batched delta a second |
| `UiStore` | Tile filter and search, selection, mode (design or trace), sidebar tab | The user and the agent's UI directives. Mirrored in the URL |
| `IntegrationStore` | The open version, its graph, the draft and its diagnostics | REST |
| `TraceStore` | Execution list, the selected execution, payload cache, live tail | REST and a trace SSE stream |
| `ChatStore` | Messages, the running turn, pending approvals | The chat stream |

**Main view.** The tile grid, virtualised, with the chat docked beside it and
reachable from every route. A tile is a pure function of its `FleetStore`
entry: name, state, Play/Stop, Processed, In flight, Failed, a sparkline. The
agent filters tiles by writing to `UiStore`, the same way the search box does.

**Canvas.** Two canvases, not one nested graph:

- `/i/[id]`: flows as nodes, edges from the channels between them.
- `/i/[id]/f/[flow]`: steps as nodes, each with a chip naming its function;
  router branches and error routes as edges.

Semantic zoom is a drill: zooming into a flow node past a threshold, or
double-clicking it, navigates to its canvas with a fit animation, and zooming
out past the lower threshold returns. Node counts stay small, each level has
its own layout, and the URL always says where you are. Layout is ELK
(layered), computed in a worker; positions a user moves are stored with the
version as layout, never in the DIL.

**Sidebar.** One component for integration, flow and step, keyed by address:

- **Config**: a form generated from the option schema of the function.
  Required options and options of tier `core` first, the rest under Advanced.
- **Stats**: throughput, latency percentiles, errors, from the rollups and
  `/analytics`.
- **Version**: history and the DIL diff between any two versions.
- **Notes**: Markdown, human or AI, marked which.

**Design mode.** Edits change the draft (canonical JSON), the workbench
validates it on a debounce, and diagnostics land on the node and the option
they name. Save makes a version. An AI edit arrives as a proposed draft and is
shown as a diff, on the canvas (added, changed, removed nodes) and as text,
before anything is saved. Limit to state plainly: DIF's printer normalises DIL
text, so a visual edit does not preserve hand formatting or comments of the
part it touches.

**Trace mode.** The same canvas, read-only, with an execution list. Selecting
an execution lights its path; each node shows its processing time and status.
Opening a node splits the inspector: input left, output right, a diff toggle,
headers under the body. From there: Replay, and Edit and replay, which opens
the input in an editor and always shows the dry run first. A step that must be
tested alone runs in the workbench (`dif_trace`), labelled as a sandbox run.

## 6. The agentic factory loop

The agent runs in the Factory, as a loop on the Messages API with tools the
Factory defines. Its tools are thin wrappers over the same services the REST
handlers call, so the agent can do nothing the product cannot. The slice 3
subagent reads the `claude-api` skill and the Go SDK documentation before it
writes the loop; the model is `claude-opus-5-5` unless you choose another.

| Tier | Tools | Gate |
|---|---|---|
| Read | `fleet_list`, `integration_get`, `stats_query`, `errors_list`, `analytics_query`, `history_search` (transitions only), `rollout_status`, `catalog_search`, `catalog_get`, `dil_validate`, `dil_describe`, `dil_test`, `dil_trace`, `version_diff` | None |
| UI | `ui_filter_tiles`, `ui_open`, `ui_highlight` | None; they run in the browser |
| Draft | `draft_save` (validates and stores a draft version, answers diagnostics and a diff summary), `note_add` | None; nothing running changes |
| Mutate | `deploy`, `set_state` (play, stop), `scale`, `rollback`, `replay`, `archive` | A change request a human approves |
| Sensitive read | `trace_payload_get` | The user shares that payload in the conversation |

The authoring tools are DIF's own MCP tools on the workbench, passed through
by an allow list: they are already sized for a context window and already
refuse to return option values.

**Human in the loop, enforced by the server, not by the prompt:**

1. A mutating tool executes nothing. It creates a change request and answers
   its id.
2. The change request carries what the human needs: the DIL diff, the
   validation and test results, the capability manifest and what it adds over
   the running version (new hosts, files, environment variables), the scale
   bounds, and for a replay its dry run.
3. The chat shows it as a card. Approve is a REST call with the user's own
   session and the hash of the payload that was shown; a payload that changed
   since cannot be approved.
4. The Factory executes, and the result goes back to the agent as the tool
   result. Reject goes back the same way.

Guardrails beyond the approval: the Factory's Kubernetes role reaches one
namespace and a fixed set of resource kinds; each integration runs with
`--sandbox` and only the grants of its approved manifest, so a prompt
injection cannot make a deployed flow reach a host nobody approved; replica
and integration quotas; error texts and payloads are marked as data in tool
results; every tool call is audited; a token budget per session.

The same tools, with the same tiers, are served as an MCP endpoint of the
Factory in slice 6, for agents outside the UI.

## 7. Roadmap: six vertical slices

Each slice ends in something a person can click through and an acceptance
script that proves it. Slices run in order; 5R can start as soon as it is
approved, in parallel with slices 2 to 4, because it lives in another
repository.

### Slice 1: one runtime, live tiles

Demo: `aif serve` with one integration seeded from DIF's timer example. The
tile counts up. Stop freezes it, Play resumes it. Kill the runtime: the tile
is degraded within 5 seconds.

- **Contract (lead):** `api/openapi.yaml` v0, the SSE event types, `/status`
  fixtures recorded from a real `dif`.
- **1A backend:** `cmd/aif`, `store` with migrations, the monitor client, the
  `Orchestrator` interface with the `process` implementation (starts local
  `dif run` processes; development only), the poller with counter rollups,
  REST for list, get, play, stop, the SSE hub.
- **1B web:** the SvelteKit app, the generated client, `FleetStore`, the tile
  grid, Play/Stop, a connection banner, the chat dock as an empty shell.
- **Acceptance:** the demo as a Playwright run against a real `dif` binary;
  table tests for a counter reset; a poller test against a fake runtime; no
  goroutine left after shutdown.

#### Slice 1: what was decided

Done 2026-12-05: `aif/1-backend` and `aif/1-web` merged into `main`. On
`main`, all of these pass: `gofmt`, `go vet`, `go test` (with a real `dif`),
the race detector in WSL, the end-to-end test of the demo against a real `dif`,
`npm run check`, 105 Vitest tests, and 35 Playwright specs against the mock.
The two core Playwright specs also pass against the real Factory and a real
`dif`. A manual check confirmed the rest: a killed runtime is restarted within
a second; a hard-killed Factory takes its runtime with it on Windows; the page
shows the last known state, then recovers by itself; totals carry on across a
Factory restart.

Where slice 1 differs from what is written above, or adds to it:

- **States.** A runtime that exits reads `failed` (and is started again with a
  backoff of 1 s, doubling to 30 s), not `degraded`. `degraded` means an
  instance that runs but does not answer, is not ready, or has a failed
  source. That is the contract's state table.
- **Counts** are the sums over all flows of an integration; slice 2 narrows
  them to entry flows. Each instance is polled one request at a time, so an
  older answer can never be taken in after a newer one (an earlier version
  counted 22 for 12).
- **Shutdown order:** end the streams, stop HTTP, drain the runtimes while
  still polling them, take a last poll and flush, then close the orchestrator.
- **Runtime directories** are `<data>/runtimes/i-<id>`: a bare id such as
  `con` or `nul` cannot name a directory on Windows.
- **Not in the contract:** 403 for a request whose Host is not loopback or a
  cross-origin request that changes something (without `--allow-remote`);
  405 with `Allow`; a 503 problem on `/api/events` while stopping; `Location`
  on a 201. Request keys must match the contract's names exactly, case
  included. A request body may be up to 6 x 4 MiB + 64 KiB, so that a JSON-escaped 4 MiB
  source fits; the 4 MiB rule is checked on the decoded source.
- **Known limits.** On Windows a graceful stop of a runtime needs a console
  shared with the Factory; without one (a service, a detached process) the
  runtime is killed outright. On Unix a Factory that is killed, not stopped,
  leaves its runtimes running (Windows uses a job object). A runtime that
  hangs without ever answering shows `starting` for up to 60 s. After the
  Factory returns, the page can take about 20 s to reconnect: its retry
  backoff caps at 10 s.

For the contract of slice 2:

- **Pings the browser can see.** The 15-second pings are SSE comments, which
  `EventSource` never surfaces, so the page cannot tell a silently dead stream
  from a quiet fleet. That is harmless on a direct connection, which closes,
  but not behind a proxy that keeps it open. Make it a named event
  (`event: ping`) and let the page watch for it.

### Slice 2: DIL, versions and the canvas in Design mode

Demo: import DIF's multi-flow program example. The integration canvas shows
its flows; drill into one and see its steps; open a step, change an option,
save version 2, read the diff, deploy it. An invalid option shows its
diagnostic on the node and cannot be deployed.

- **2A backend:** a minimal MCP client (one JSON-RPC POST per call), the
  workbench as a second local process, the `dil` package (graph model,
  addresses), versions, the validate, convert, describe and catalog routes,
  notes, the deploy pipeline (validate, render, apply, watch, record), stats
  per flow.
- **2B web:** the two canvases, ELK layout, the drill, breadcrumbs, the
  sidebar with its four tabs, the schema form, the diff viewer, draft state.
  The Trace switch is there and disabled.
- **Acceptance:** the demo; a round trip test (text to JSON to graph to JSON
  to text) over every DIF example that builds; the graph of a known program
  matches a golden file.

#### Slice 2: what was decided

Done 2026-12-06: `aif/2-backend`, `aif/2-web` and `aif/2-limit` merged into
`main`. On `main`, all of these pass:
- `gofmt`, `go vet`, and `go test` with a real `dif`, including the large-document
  test (512 KiB in about 30 s per create, edit or save);
- the round trip over DIF's examples: 148 tried, 144 passed, 4 skipped because
  they do not validate on their own, 0 failed;
- the race detector in WSL, and both end-to-end demos;
- `npm run check`, 223 Vitest tests, and 71 Playwright specs against the mock;
- the two core specs and the design spec, against the real Factory and a real
  `dif`.

A manual check through the API and the browser pane confirmed the rest. An
invalid draft shows its diagnostics on the right steps; save answers 422 with
`invalid-document`; discard leaves `no-draft`.

The demo is `examples/orders.dil`, written for it: four flows, a router, two
queues, a flow link and an error handler, needing no outside system. DIF's own
examples have at most three small flows.

Where slice 2 differs from what is written above, or adds to it:

- **Documents are at most 512 KiB** (not 4 MiB). Canonical DIL JSON is about
  ten times the text, and DIF's validation and description grow faster than
  the number of flows. At 1 MiB `dif_validate` alone took a minute. The
  workbench runs with `--max-bytes` 64 MiB and 60 s per call; a timeout answers
  503 with `code: workbench-timeout`. A request body may be up to
  6 × 512 KiB + 64 KiB, so that an escaped document fits.
- **Counting per version.** An integration's count is, for each version that
  ran, what that version's entry flows counted (all its flows when it has
  none), summed. Each minute of the stats is stored by the same rule when it
  is counted, so history never changes after a deploy. How a version counts is
  fixed once. A version made in slice 1 that ran keeps counting all its flows.
- **Problem codes.** `no-draft`, `stale-base`, `no-change`, `invalid-document`,
  `workbench-unavailable` and `workbench-timeout` tell apart answers that share
  a status.
- **Options may be any JSON value** in a graph (`OptionValue`). A few valid DIF
  documents write a list or an object. The form shows such a value as
  read-only JSON; it is changed in the source.
- **Edits keep the canonical JSON byte for byte** apart from the value edited,
  so one edit of a single-line value changes one line of the canonical text.
  Strings are escaped as DIF escapes them. A value with line breaks is printed
  over several lines by DIF.
- **A no-op edit without a draft** answers the draft the base would make and
  stores nothing.
- **Visual edits rewrite the document in DIF's layout, without comments.** The
  source tab says so.
- **Known limits.**
  - The workbench is not restarted when it hangs without exiting; calls time
    out and answer 503.
  - A document with several integrations reusing a flow id takes the first.
  - The integration canvas fits four layers at about 0.55 zoom, so node text is
    small until you zoom in, and it does not refit on a window resize.
  - In a narrow window the header's breadcrumb overlaps the version picker's
    label.
  - Diagnostics are shown only for the draft: a stored version keeps none.

### Slice 3: the agent, with approvals

Demo: "show me what is failing" filters the tiles. "Why is orders failing?"
gets an answer from errors and analytics. "Build an integration that polls
this API every minute and posts to that one" gets a draft, a diff, validation
and test results and a capability manifest; Approve deploys it, Reject changes
nothing.

- **3A backend:** the loop, the tool registry with tiers, change requests,
  chat persistence, the chat stream, audit.
- **3B web:** the chat dock, streaming, tool call chips, the approval card
  with the diff, UI directives.
- **3C evals:** scripted conversations against a fake model for deterministic
  tests, and a small live set (create, diagnose, refuse).
- **Acceptance:** the demo; a test that no tool path reaches a mutation
  without an approved change request; a test that an approval of a changed
  payload is refused; an injected instruction in an error text is not
  followed.

#### Slice 3: what was decided

Done 2026-12-06: `aif/3-backend` and `aif/3-web` merged into `main`. On `main`,
all of these pass:
- `gofmt`, and `go vet` with every build tag;
- `go test` with a real `dif`, and the race detector in WSL;
- the three end-to-end demos (slices 1 to 3);
- `npm run check`, 323 Vitest tests, and 97 Playwright specs against the mock;
- the four Playwright specs for a real backend, against the real Factory and
  a real `dif`.

**Not verified: a real conversation with Claude.** This machine has no
credentials, so the assistant reports itself unavailable, with the reason. The
live evaluations (create, diagnose, an injected instruction) skip. To run them:
`ant auth login` (or set `ANTHROPIC_API_KEY`), then
`AIF_DIF_BIN=<dif> go test -tags liveeval -count=1 -v -run LiveEval ./internal/agent/`.
The assistant's request shape is tested only against a fake Messages API.

Where slice 3 differs from what is written above, or adds to it:

- **The model and its settings:**
  - `claude-opus-5-5`, through the official Go SDK (`anthropic-sdk-go/v2`,
    v2.18.0), isolated behind a `Model` interface in one package.
  - Adaptive thinking, effort `medium` by default (`--agent-effort`), streaming,
    `max_tokens` 64000, eager input streaming with every tool input validated.
  - Server-side `fallbacks: "default"`, and `drop_block` for thinking blocks
    whose prefix no longer matches.
  - Prompt caching on a frozen system prompt and tool list.
  - A token budget of 2,000,000 per conversation, and at most 40 tool calls per
    turn.
- **The transcript is stored exactly and only appended to.** Entries made under
  another system prompt or tool list go back without their thinking blocks; a
  turn that ends without an answer gets a closing assistant message so that
  roles keep alternating.
- **Change requests:**
  - **Executed atomically.** The check of what an approval assumes (the
    deployed version and desired state) and its execution happen under the
    fleet's command lock, the one every REST deploy, play and stop takes; an
    earlier version let an approval overwrite a REST deploy. A mismatch marks
    the request `stale`.
  - **What a proposal is refused for.** A wrong `payloadHash` answers 409 and
    leaves the request pending. A proposal that cannot be valid (a version that
    does not exist or is deployed, play of a running integration) is refused
    without making a request. Failing tests do not block a proposal: the human
    sees them.
  - **Reviews.** A play review shows the deployed version's validation and
    capabilities, and those new against the version that ran last. Review
    diffs keep only changed lines with context (at most 2000 lines). The list
    and `change.updated` leave the diff out.
- **Untrusted text.**
  - Every string from a runtime or a document that reaches the model is
    marked `{"untrusted": ...}` and cut, unless it has the shape of a plain
    name.
  - `get_errors` drops records whose flow is not in the deployed graph.
- **The UI applies an assistant's directive only where the user still is.**
  When the user has moved on or a dialog holds them, it becomes a button in
  the message. The page never asks the user a question on the assistant's
  behalf.
- **Events.** `chat.updated` on `/api/events` follows conversations across
  tabs and dropped streams; the outcome note of a decision is stored before
  `change.updated` is sent.
- **Known limits and follow-ups.**
  - Opus 5.5 returns its notes between tool calls in empty thinking blocks by
    default, so the chat is quiet until the final text; `display: "updates"`
    (beta) would show them, but needs a contract event for progress.
  - Approvals run synchronously (a deploy can take workbench time), locked
    per integration.
  - A turn whose conversation is deleted runs to its end.
  - In a Factory's first minute a tile's sparkline says "idle for an hour",
    because the minute still being counted is not drawn.

### Slice 4: Kubernetes, many runtimes

Demo on a local cluster: three integrations are three Deployments. Scale one
to three pods and its tile sums them. Delete a pod: it returns and no count
goes backwards. Deploy a version that cannot start: it is reverted and the
tile says why. Delete the Factory pod: messages keep flowing, and the Factory
returns showing the same fleet. A timer integration refuses a second replica.

- **4A orchestrator:** the `kubernetes` implementation: render, server-side
  apply, informers, the rollout watcher, the automatic revert, the
  scalability class.
- **4B deploy:** manifests for the Factory, the workbench, the role, the
  network policies; the script that builds the runtime image from `../dif`.
- **4C fleet and web:** per-pod polling with the worker pool and the two
  intervals, delta batching; replica badge, scale control, rollout progress,
  the pod list in the sidebar; the `scale` and `rollout_status` tools.
- **Acceptance:** the demo as a script against the cluster; orchestrator unit
  tests against a fake clientset; a poll of 300 fake pods stays inside its
  interval.

#### Slice 4: what was decided

Merged 2026-12-06: `aif/4-backend`, `aif/4-deploy` and `aif/4-web`. On `main`
all of these pass:
- `gofmt`, and `go vet` with every build tag (`cluster` included);
- `go test` with a real `dif` (the Kubernetes orchestrator against client-go's
  fake clientset), and the race detector in WSL;
- the four end-to-end demos with the process orchestrator. The new one
  reverts a version whose runtime cannot start, with DIF's error as the
  reason;
- `npm run check`, 374 Vitest tests, 116 Playwright specs against the mock;
- the five specs for a real backend, against the real Factory and a real `dif`.

**The cluster, verified later the same day.** At the merge Docker Desktop did
not start on this machine: its backend failed on stale socket files that
Windows cannot delete (`%LOCALAPPDATA%\Docker\run\dockerInference`, then
`%LOCALAPPDATA%\docker-secrets-engine\engine.sock`); a factory reset keeps
them. Moving those two folders aside let it start. Then, on kind v0.20.0 with
Docker Desktop 4.82:
- `scripts\cluster-up.ps1` built both images, made the cluster and deployed
  the Factory, after one fix: `Assert-DockerRunning` read the exit code of a
  `Start-Process` object without its handle, which Windows PowerShell leaves
  empty, so it always said Docker was not running;
- `scripts\cluster-seed.ps1` made the three demo integrations, three
  Deployments, counting in the UI;
- the cluster acceptance test passed, all seven steps (90 s).

To run it again:
1. `powershell -ExecutionPolicy Bypass -File scripts\cluster-up.ps1`
2. `$env:AIF_CLUSTER_URL='http://127.0.0.1:18080'; go test -tags cluster -count=1 -v -timeout 30m ./e2e/cluster/`

A second local setup was added beside it: `compose.yaml` at the root runs
the Factory with the process orchestrator in one container on Docker Desktop
(`docker compose up --build`); see the README.

Where slice 4 differs from what is written above, or adds to it:

- **The workbench is a sidecar in the Factory's pod,** on localhost, without
  the Factory's Kubernetes token. Not a Deployment of its own.
- **No CRD, as planned.**
  - Per integration and version: an immutable Secret; per integration: a
    Deployment (server-side apply, field manager `aif`) and a NetworkPolicy
    that admits only the Factory to port 9090.
  - The orchestrator is the one writer: it remembers what it applied and does
    not reconcile hand edits.
  - Monitor ports are reached directly, or through the API server's pod proxy
    for a Factory outside the cluster. Where policies are enforced, that proxy
    path is blocked by the integration's NetworkPolicy, so the cluster test
    uses port-forwards.
- **Scaling.**
  - The class follows from the deployed version: a singleton when a source
    fires or polls by itself (every demo integration, since they start with a
    timer).
  - Bounds are kept per integration and survive a singleton version.
  - `Replicas.wanted` is kept across Stop and Play.
- **Rollouts revert by themselves,** for both orchestrators.
  - A rollout gives up after the deadline (`--rollout-deadline`, 2 minutes)
    or after three restarts since it started, and never on a ready instance.
  - The revert target is always a version that was ready.
  - A rollout waits while stopped, starts again at Play, and is not judged on
    the first check after a Factory restart.
  - A changed runtime image is a rollout of each version onto itself.
- **The Factory has no authentication yet,** so its NetworkPolicy admits no pod
  at all. It is reached by port-forward only.
- **Known limits.**
  - **No HTTPS listener can run in an integration:** DIF's `https` and `rest`
    sources need a server identity that the integration's Secret has no place
    for.
  - **Integrations get no Service** yet.
  - **DIF's own `Dockerfile` does not build** at `7a8e705` (it copies neither
    `go.sum` nor `internal/`). `deploy/dif/Dockerfile` is a fixed copy until
    DIF is fixed.
  - **kind v0.20 on this machine** does not enforce NetworkPolicies; use v0.24
    or later.
  - **A restart mid image rollout:** after a Factory restart in the middle of a
    runtime-image rollout, old pods count as updated.

### Slice 5: Trace mode and replay

- **5R runtime (in `../dif`):** R1 and R2, planned and approved there.
- **5A backend:** the trace router (fan out, merge, references), the payload
  proxy with its permission and audit, replay with a mandatory dry run, the
  sandbox step test.
- **5B web:** Trace mode on both canvases as section 5 describes, with the
  expired, omitted and searching states.
- **5C agent:** `history_search`, `replay` behind approval, payload sharing.

Demo: a message fails at a step. Trace mode shows its path and times; the
failed node shows its input; edit a header, see the dry run, replay; the
history shows the failure and the replay under one message id. Measured in
this slice: the history window at 10, 100 and 1,000 messages a second.

#### Slice 5: what was decided

Merged 2026-12-06, after slice 6. AIF: `aif/5-backend` and `aif/5-web`, on
the contract 0.7.0 with two amendments from review. DIF: its plan
`docs/plan-aif-trace.md` was approved by the owner, then built in three
slices (`trace/1-cursor`, `trace/2-inspect-state`, `trace/3-inspect-timeline`),
each reviewed and fixed, and merged into DIF's local `main` (`515864c`), not
pushed.

On AIF's `main` all of these pass:
- `gofmt`, and `go vet` with every build tag, also for Linux;
- `go test` without `dif`, and with a `dif` built from DIF `515864c`;
- the race detector in WSL;
- the seven end-to-end demos with that `dif`. The new one, the trace demo:
  - a message fails;
  - the list shows it;
  - its trace, and the failed step's input and output;
  - a dry run, then a replay with a corrected header;
  - `related=true` shows both executions;
  - a payload read refused without the payload group, and allowed with it;
- `npm run check`, 529 Vitest tests, and 160 Playwright specs against the
  mock;
- the seven specs for a real backend, against the real Factory and that
  `dif`, Trace mode included.

In DIF, slice 3's contract test plays the same sequence against a real
service over HTTP.

**The history window, measured.** 512 MiB per instance, a five-step flow
that records about 3.25 KB per message (`e2e/window`, build tag `window`):

| Rate | History grows by | Window |
|---|---|---|
| 10 a second | 32 KB/s | 4 h 36 min |
| 100 a second | 325 KB/s | 27 min |
| 1,000 a second | 3.2 MB/s | 2 min 47 s |

The window is the number to show in the UI (each instance's `oldest`), and
the profile and `maxValueBytes` are the levers. At 1,000 a second the
history holds minutes, not hours.

Where slice 5 differs from what is written above, or adds to it:

- **Access to payloads is not a role.** It is held beside the roles
  (`--oidc-payload-group`), and no role implies it. `local` has it in open
  mode. A token, and so an MCP client, never has it.
- **What needs it:**
  - reading a message at a state;
  - sharing one with the assistant;
  - replaying with corrections, and approving a replay that has them.

  The assistant sees a payload only when its user shares one. It may
  propose replay corrections only in a conversation whose owner has access.
- **A replay always has a dry run first,** enforced by the Factory:
  - a replay needs the hash of a dry run of the same request, by the same
    user, in the last 10 minutes;
  - the hash is used once;
  - at the approval of a proposed replay, the Factory plans again, and a
    plan that differs from the reviewed one makes the change `stale`.
- **A step runs again on its input:** clients send the step's parent state
  with `from` set to the step. A message whose last execution or replay
  completed is skipped (there is no force).
- **Tokens:**
  - **DIF's inspect and replay tokens** are made per integration and never
    leave the Factory. With the process orchestrator they are in the
    child's environment and in memory. In Kubernetes they are in one Secret
    per integration.
  - **With `--monitor-access proxy`** (a Factory outside the cluster) they
    are never sent through the API server's pod proxy. Reading states and
    traces and replaying then answer `instance-unavailable`; lists and the
    live stream work.
- **The Factory stores no transition and no payload.** Traces fan out to the
  instances. The live stream follows each instance's `/history?after=` only
  while a page listens. It says when it skips (`expired`, `replaced`,
  `behind`) and never resends old executions after a restart.
- **Tracing is on by default** (`all`, 512 MiB, 24 h, 256 KiB values), also
  for integrations made before slice 5, whose runtimes restarted once.
- **The audit** (payload reads, shares, dry runs, replays: who, what, when,
  never values) is in the table `audit_log` and the log. There is no API to
  read it yet.
- **Known limits:**
  - **Masking** of credential headers is by name, and only in real maps. A
    header holding JSON as text, and bodies, are not masked.
  - **A parent DIF could not read** for another reason than expiry is
    answered `not-found`.
  - **The replay panel's wording for a skipped dry run** does not name the
    step it would have entered at.
  - **One older canvas spec** (`design.spec.ts`, zooming into a flow) is
    flaky, before slice 5 too.

### Slice 6: the swarm

- The autoscaler, with bounds and cooldown.
- A sentinel agent on a schedule: it triages failing or backed-up
  integrations and files change requests. It approves nothing; a policy may
  auto-approve a named narrow class (a scale inside the bounds).
- The Factory's own MCP endpoint.
- Pooled placement: several small integrations in one runtime (`--dir` over a
  projected volume), for cost.
- OIDC and roles (viewer, operator, approver, payload reader); egress
  policies generated from capability manifests; R4.
- Optional: Postgres and leader election for a highly available Factory.
- A load test: 100 integrations on 300 pods, tiles within 3 seconds of the
  runtime.

#### Slice 6: what was decided

Merged 2026-12-06, before slice 5 (which waits for its DIF plan):
`aif/6-access`, `aif/6-runtime` (joined to access before its merge) and
`aif/6-web`. The contract is 0.6.0. On `main` all of these pass:
- `gofmt`, and `go vet` with every build tag, also for Linux;
- `go test` with and without a real `dif`, and the race detector in WSL;
- the six end-to-end demos with the process orchestrator. The new ones:
  - access: sign in as an operator through a fake issuer, propose through
    the scripted assistant, refused approval as the operator, approval as an
    approver;
  - sandbox: a granted flow runs, and a version that needs what cannot be
    granted is refused with 422;
- `npm run check`, 445 Vitest tests, and 139 Playwright specs against the
  mock;
- the six specs for a real backend, against the real Factory in open mode
  and a real `dif`.

**Not verified:**
- **A real issuer:** sign-in is tested against a fake issuer in the tests.
- **A real cluster** for slice 6's own features (the autoscaler, egress
  policies): slice 4's acceptance has since run on kind, slice 6's has not.
- **The sentinel with the real model:** there are no credentials here; its
  tests use the scripted model.

Where slice 6 differs from what is written above, or adds to it:

- **Built:**
  - **Sign-in:** OIDC sign-in (code flow with PKCE) with server-side
    sessions of 12 hours.
  - **Roles:** viewer, operator, approver, admin, on every operation
    (`x-aif-role`).
  - **Personal access tokens,** which never approve, reject or make tokens.
  - **Ownership:** conversations by owner, and who requested and decided
    each change.
  - **The Factory's MCP endpoint** at `/mcp`.
  - **Sandboxed runtimes,** granted exactly their version's capabilities.
  - **The autoscaler.**
  - **The sentinel.**
- **Two modes:**
  - **Open mode:** no issuer, loopback only. Every request is the user
    `local` with every role, so slices 1 to 4 run as before.
  - **`--allow-remote` needs an issuer.** Startup refuses it without one.
  - **The kind cluster runs in open mode:** the overlay `deploy/kind/open`
    listens on the pod's loopback only. It is reached by port-forward, and
    probed with `aif probe`. The base `deploy/k8s` runs in oidc mode; its
    `--oidc-role` group names are placeholders.
- **Not in slice 6, though listed above:**
  - **The payload reader role:** it belongs with slice 5's payload proxy.
  - **Auto-approval of a narrow class:** the sentinel only proposes.
  - **Pooled placement.**
  - **Postgres and leader election.**
  - **The load test:** it needs a cluster.
  - **R4:** DIF's record policy.
- **The sandbox:**
  - Every runtime runs with DIF's `--sandbox`, its `permissions` granting its
    version's capabilities.
  - **A version whose capabilities are not yet known runs granted nothing.**
    That never means granted everything. The Factory retries their derivation
    every 30 seconds.
  - **What cannot be granted is refused before it runs (422):**
    - a target known only per message (DIF's `dynamic`: `${...}`, `@{...}`,
      `ENC(...)`, `*`);
    - a listener on port 0, which DIF cannot grant;
    - a step that declares no capabilities.

    After an upgrade, a running version that needs any of these reads
    `failed`.
  - **In a cluster:** an egress NetworkPolicy per integration allows DNS to
    kube-dns and the ports of its `net.connect` grants. Hosts are enforced by
    DIF, not by the network.
- **Attribution:**
  - **The sentinel acts as the fixed user `sentinel`:** it proposes as
    `requestedBy {kind: sentinel}`.
  - **No agent writes over a note written by a person,** or by another user.
  - **A logout the Factory cannot complete answers 503** (amended in the
    contract), and the UI says the session still counts.
- **Known limits:**
  - **Passive FTP and FTPS** are blocked where NetworkPolicies are enforced:
    their data ports are chosen by the server.
  - **The sentinel's "backed up" rule** needs 5 minutes of data, so it finds
    nothing in the first 5 minutes after a Factory restart.
  - **Interrupted sign-ins:** a sign-in in progress across a Factory restart
    ends as `authError=expired`.
  - **Gaps in the contract:**
    - there is no list of users, so an admin types a user id;
    - there is no cheap "cannot be granted" flag on the summary;
    - nothing warns before a session's 12 hours end.

## 8. How subagents build it

The lead is the main Claude Code session. It owns this plan, writes the
contract, briefs, reviews, merges and runs the acceptance script. It writes no
feature code of a work package.

Per slice:

1. **Contract commit on `main`, by the lead**: the OpenAPI changes, the event
   types, fixtures. Everything two packages share is decided here, so that
   packages do not negotiate with each other.
2. **One implementer subagent per work package**, each in a git worktree of
   its own on a branch `aif/<slice>-<package>`, packages of a slice in
   parallel. A package owns its paths (`internal/` and `cmd/` for backend,
   `web/` for web, `deploy/`, `e2e/`); no two packages of a slice touch the
   same file.
3. **Each package ends green**: `gofmt -l .`, `go vet ./...` and
   `go test -count=1 ./...` for Go (the race detector in WSL, as DIF does);
   `npm run check`, `npm test` and `npm run build` for web.
4. **A reviewer subagent with a fresh context** gets the diff and the slice's
   section of this plan, not the implementer's summary.
5. **Merge with `--no-ff`**, backend first, and the lead runs the slice's
   acceptance script on `main`. A slice is done when that script passes, not
   when its packages say so.
6. **The lead records** in this file what the slice decided differently, as
   DIF's plans do.

A brief names: the goal in one paragraph; the paths the package owns; the
contract files and the DIF documents to read; what is out of scope; the
commands that must pass; and that a conflict between this plan and what DIF
actually does is reported, not worked around.

Repository layout:

```
cmd/aif/            the Factory binary
internal/           api, agent, dil, fleet, orchestrator/{process,kube},
                    runtime (monitor and MCP clients), store, trace
api/openapi.yaml    the contract
web/                the SvelteKit app
deploy/             manifests
e2e/                acceptance scripts
docs/               this plan, later the reference
```

## 9. Decisions to confirm

| | Decision | Recommended | Alternative |
|---|---|---|---|
| D1 | How a runtime gets its flows | File mode, immutable versioned Secrets, rollouts (3.2) | Gateway pushes: per-flow pause and instant installs, but pods with state and a Factory the data plane depends on |
| D2 | Factory language and database | Go; SQLite behind an interface | Postgres from day one, if the Factory must be highly available at once |
| D3 | CRD and operator | Not in this plan | An `Integration` CRD from slice 4, if GitOps or `kubectl` must be able to deploy |
| D4 | Where the agent loop runs | In the Factory, on the Messages API, `claude-opus-5-5` | Anthropic's Managed Agents hosting the loop, with the Factory's tools as custom tools: less loop code, session history kept at Anthropic |
| D5 | Payloads over HTTP from a runtime (R1) | Yes, behind a token of its own | On a listener of its own, if the monitor port must stay value-free |
| D6 | Local cluster for slice 4 | kind | k3d, or a shared development cluster. Either needs Docker on the development machine |

## 10. Risks

- **The history window is shorter than people expect** at volume (4.3).
  Measured in slice 5; shown in the UI instead of hidden.
- **Singleton integrations have a gap on every deploy** (`Recreate`), and a
  version that validates can still fail to start (a port, an unreachable
  system). The automatic revert bounds the gap; it does not remove it.
- **Visual editing normalises DIL text** (section 5). If hand-written text
  must survive, canvas edits have to become text patches, which is a larger
  piece of work.
- **1 MiB per Secret.** A program with large embedded resources (XSLT,
  schemas) needs several Secrets in a projected volume; the renderer splits by
  document from the start.
- **Runtime changes need approval in another repository.** Slices 1 to 4 need
  none. Slice 5 is blocked on R1.
- **This plan read DIF's documentation, not all of its code.** The first task
  of every backend package is to check the DIF behaviour it builds on against
  a running `dif`, and to report a difference.
- **The agent can be wrong with confidence.** Nothing it proposes runs without
  the workbench's validation and a human's approval, and every deployed flow
  is bounded by its capability grants.
