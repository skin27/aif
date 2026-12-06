-- Slice 5: trace mode. The trace profile of an integration, access to
-- payloads on a session, payloads shared into a conversation, change
-- requests that replay, and the audit of payload reads, shares, dry runs and
-- replays. Times as in 0001. No transition and no payload of a runtime is
-- kept here: the runtimes are the store of provenance.

-- What the runtimes of an integration record in DIF's message history:
-- 'off', 'marked' or 'all'. Every integration records all, also those made
-- before slice 5.
ALTER TABLE integration ADD COLUMN trace_profile TEXT NOT NULL DEFAULT 'all'
    CHECK (trace_profile IN ('off', 'marked', 'all'));

-- Whether a session has access to payloads: from the payload group of the
-- issuer's roles claim at its sign-in. A token never has it.
ALTER TABLE auth_session ADD COLUMN payloads INTEGER NOT NULL DEFAULT 0;

-- A message of a conversation may be a payload the user shared with the
-- assistant: role 'share', with share the JSON of what was shared (a
-- PayloadShare of api/openapi.yaml). It is delivered to the assistant at its
-- next turn, as a note is. SQLite cannot change a CHECK, so the table is made
-- again.
CREATE TABLE chat_message_new (
    session_id  TEXT NOT NULL REFERENCES chat_session (id) ON DELETE CASCADE,
    seq         INTEGER NOT NULL,
    id          TEXT NOT NULL UNIQUE,
    role        TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'note', 'share')),
    created_at  INTEGER NOT NULL,
    text        TEXT NOT NULL,
    context     TEXT NOT NULL DEFAULT '',
    tool_calls  TEXT NOT NULL DEFAULT '',
    stop_reason TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT '',
    delivered   INTEGER NOT NULL DEFAULT 1,
    share       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (session_id, seq)
);

INSERT INTO chat_message_new (session_id, seq, id, role, created_at, text, context, tool_calls, stop_reason, error, delivered)
    SELECT session_id, seq, id, role, created_at, text, context, tool_calls, stop_reason, error, delivered
    FROM chat_message;

DROP TABLE chat_message;
ALTER TABLE chat_message_new RENAME TO chat_message;

-- A change request may replay a message: kind 'replay', with replay the JSON
-- of what it replays (a ReplayChange of api/openapi.yaml). The table is made
-- again for the CHECK, with every column 0004 and 0005 gave it.
CREATE TABLE change_request_new (
    id                TEXT PRIMARY KEY,
    integration_id    TEXT NOT NULL,
    kind              TEXT NOT NULL CHECK (kind IN ('deploy', 'play', 'stop', 'scale', 'replay')),
    version           INTEGER NOT NULL DEFAULT 0,
    replicas          INTEGER NOT NULL DEFAULT 0,
    status            TEXT NOT NULL CHECK (status IN ('pending', 'executed', 'failed', 'rejected', 'stale')),
    title             TEXT NOT NULL,
    rationale         TEXT NOT NULL,
    payload_hash      TEXT NOT NULL,
    assumed_version   INTEGER NOT NULL,
    assumed_desired   TEXT NOT NULL,
    assumed_replicas  INTEGER NOT NULL DEFAULT 0,
    review            TEXT NOT NULL,
    session_id        TEXT NOT NULL DEFAULT '',
    tool_use_id       TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL,
    decided_at        INTEGER NOT NULL DEFAULT 0,
    outcome           TEXT NOT NULL DEFAULT '',
    requested_by_kind TEXT NOT NULL DEFAULT 'assistant',
    requested_by_id   TEXT NOT NULL DEFAULT 'local',
    requested_by_name TEXT NOT NULL DEFAULT 'local',
    decided_by_id     TEXT NOT NULL DEFAULT '',
    decided_by_name   TEXT NOT NULL DEFAULT '',
    replay            TEXT NOT NULL DEFAULT ''
);

INSERT INTO change_request_new (id, integration_id, kind, version, replicas, status, title, rationale, payload_hash,
        assumed_version, assumed_desired, assumed_replicas, review, session_id, tool_use_id, created_at, decided_at, outcome,
        requested_by_kind, requested_by_id, requested_by_name, decided_by_id, decided_by_name)
    SELECT id, integration_id, kind, version, replicas, status, title, rationale, payload_hash,
        assumed_version, assumed_desired, assumed_replicas, review, session_id, tool_use_id, created_at, decided_at, outcome,
        requested_by_kind, requested_by_id, requested_by_name, decided_by_id, decided_by_name
    FROM change_request;

DROP TABLE change_request;
ALTER TABLE change_request_new RENAME TO change_request;
CREATE INDEX change_request_created ON change_request (created_at);

-- What an audited payload read, share, dry run or replay was about: the
-- integration, the trace and the state ('' for none). Never a value.
ALTER TABLE audit_log ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_log ADD COLUMN trace_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_log ADD COLUMN state_id TEXT NOT NULL DEFAULT '';
