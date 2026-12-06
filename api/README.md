# The contract

`openapi.yaml` is the contract between the Factory backend and the web UI.
The backend serves exactly what it describes; the web client and its types
are generated from it. A change to it is a commit of its own on `main`, made
before the packages that depend on it start.

## Fixtures

`fixtures/` holds answers recorded from a real `dif`, for tests that must not
need one.

- `dif-status-timer.json`: `GET /status` on the monitor port of
  `dif run --file testdata/timer.json --monitor-address 127.0.0.1:PORT`, about
  six seconds after the start (reformatted, values unchanged). Recorded
  2026-12-05 from `dif` at commit `7a8e705`.

What the recording shows about `/status`, which the documentation of DIF does
not spell out:

- The fields of a flow are capitalised (`ID`, `State`, `Completed`, `Failed`,
  `InFlight`, `Source`): the Go struct has no JSON names. `Group` is the
  exception (`group`, left out when empty).
- `Since`, `LastCompleted` and `LastFailed` are RFC 3339 with the offset of
  the runtime's local time zone, not UTC. A time that never was is
  `0001-01-01T00:00:00Z`.
- `DurationNanos` is the total processing time of the completed messages: the
  mean is it divided by `Completed`.
- `queues` is `null` when there are none, where `stores` is `[]`.
- `groups`, `history`, `reload` and the other optional objects are left out
  when they do not apply.
- `/readyz` answers `200` with the text `ok` when ready.

### Slice 2: the workbench and the Factory's DIL answers

Recorded 2026-12-05 from `dif` at commit `7a8e705`, running as the workbench:
a runtime without flows, with its MCP endpoint and the sandbox on.

```sh
DIF_MCP_TOKEN=<32 or more characters> dif run --dir <an empty directory> --watch \
  --mcp-address 127.0.0.1:PORT --sandbox
```

`examples/orders.dil` (four flows, a router, two queues, a flow link and an
error handler) is the document they are recorded for.

`fixtures/dif-mcp/` holds whole JSON-RPC answers of the endpoint, as a client
of the stateless revision 2026-07-28 receives them, for hermetic tests of the
Factory's MCP client:

- `tools-list.json`: the 13 tools of a runtime that is not a gateway.
- `validate-orders.json`, `validate-orders-bad-options.json` (the document
  `orders-bad-options.dil`, with two unknown options) and
  `validate-orders-syntax-error.json` (a stray `{`).
- `describe-orders.json`, `describe-orders-bad-options.json`.
- `convert-orders-to-json.json` and `convert-orders-json-to-dil.json`: the
  canonical DIL JSON, and that JSON printed back as DIL text
  (`orders-canonical.dil`).
- `catalog-list.json` and `catalog-get-<name>.json` for the seven steps the
  example uses.
- Slice 3, for the review of a change request:
  - `validate-capabilities.json`: `dif_validate` of `reach.dil`, a flow that
    calls an HTTPS endpoint and writes files. Its `capabilities` list what the
    program may touch: per entry `flow`, `step`, `kind` (`net.connect`,
    `fs.read`, `fs.write`, `env`; `net.listen` for listeners) and `target`.
    `examples/orders.dil` has none.
  - `test-pass.json` and `test-fail.json`: `dif_test` of DIF's example
    `steps/impl/examples/flowlink-action/1-call-another-flow.dil`, as it is
    and with one expectation broken. The answer is
    `{total, passed, failed, durationMs, results}`; per result `name`, `flow`,
    `passed`, `failures` (when it failed) and a `trace` of the steps with the
    body before and after each one. The Factory's `TestReport` leaves the trace
    and the bodies out.
  - `trace-orders-price.json`: `dif_trace` of the flow `price` of
    `examples/orders.dil` with the body `{"amount":42}`: `flow`, `status`,
    `trail`, `output` (body and headers) and `steps`.

The Factory's own answers for the same document, in the shapes of
`openapi.yaml`, made by the script that recorded the above from those answers
exactly as the contract describes:

- `factory-graph-orders.json`: the graph of `examples/orders.dil`. The
  backend's graph of that document must equal it (the golden test of slice 2).
- `factory-catalog-orders.json`: `GET /api/catalog/{name}` for those seven
  steps, keyed by name; `factory-catalog-list.json`: `GET /api/catalog`.
- `factory-validation-orders-bad-options.json`: the validation of
  `orders-bad-options.dil` (its `checkedAt` is made up).

What the recordings show about the workbench, which DIF's documentation does
not spell out:

- A tool answers in `result.structuredContent`, and the same JSON as text in
  `result.content[0].text`. A failing tool has `result.isError: true` and only
  the text, which is a message, not JSON.
- `dif_validate` answers `{valid, error?, diagnostics, capabilities}` and never
  fails as a tool: an invalid document is `valid: false`. A diagnostic's `file`
  is always `inline.dil` for an inline source; the Factory leaves it out. A
  syntax error is a diagnostic with code `syntax-error` and `flow: ""`; the
  Factory leaves empty fields out.
- `dif_describe` fails as a tool (`isError`) on a document that does not
  validate. It answers `{documents, flows, links}`: per flow its steps with
  their kind, the name of their step and their outbound links (target, rule,
  language; never an expression or an option value), its error handler and
  the options it still needs (`configuration`). `links` are the message paths
  between flows (`from`, `step`, `to`, `kind`: `queue`, `flowlink`, ...): the
  Factory's `Graph.links`.
- `dif_convert` answers `{format, content}`, with the converted document as
  text in `content`. Without `to` it converts to JSON. The canonical JSON has
  every collection as an array, the steps of a flow in the order of the text,
  links as pairs of `out` and `in` with the same generated id (`l1`, `l2`, ...
  per flow), and an error handler as a step of type `error` with the URI
  `failedexchange`. Converting it back gives DIL text in DIF's own layout,
  without the comments of the original; converting that text again gives the
  same JSON.
- `dif_catalog_list` answers `{steps}`, one entry per name and kind (139).
  `dif_catalog_get` answers `{name, steps}`, one per kind, with `options`
  (`name`, `type`, `title`, `description`, `default`, `enum`, `minimum`,
  `required`), `capabilities`, `effect` and `examples`. Every option is a
  scalar: `string`, `integer`, `number` or `boolean`. A step that is a sink
  in a flow may have only an `action` in the catalog (`queue`, `log`,
  `setbody`): hence `StepNode.catalogKind`.
