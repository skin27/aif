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
