-- Slice 3: the assistant's conversations, change requests and the audit log.
-- Times as in 0001: milliseconds since the epoch, 0 for never.

CREATE TABLE chat_session (
    id          TEXT PRIMARY KEY,
    title       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    tokens_used INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX chat_session_updated ON chat_session (updated_at);

-- The conversation as people see it: what the user sent, each turn of the
-- assistant (its text and tool calls), and what the Factory told it (notes).
-- context and tool_calls are JSON, '' when there are none. A note is
-- delivered once the assistant has received it, as part of the next message
-- of the user. error is, for a turn that ended in an error, what failed.
CREATE TABLE chat_message (
    session_id  TEXT NOT NULL REFERENCES chat_session (id) ON DELETE CASCADE,
    seq         INTEGER NOT NULL,
    id          TEXT NOT NULL UNIQUE,
    role        TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'note')),
    created_at  INTEGER NOT NULL,
    text        TEXT NOT NULL,
    context     TEXT NOT NULL DEFAULT '',
    tool_calls  TEXT NOT NULL DEFAULT '',
    stop_reason TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT '',
    delivered   INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (session_id, seq)
);

-- The conversation as the model's API saw it: every message sent to it and
-- received from it, content blocks as they were, appended to and never
-- changed. content is a JSON array of blocks; prompt is the fingerprint of
-- the system prompt and tools the entry was made under.
CREATE TABLE chat_transcript (
    session_id TEXT NOT NULL REFERENCES chat_session (id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    role       TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content    TEXT NOT NULL,
    prompt     TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
);

-- A change to what runs, proposed by the assistant and decided by a human.
-- It outlives its conversation and its integration: it is part of the audit.
-- review is JSON, made when it was proposed; assumed_version and
-- assumed_desired are what it assumes of the integration; tool_use_id the
-- tool call of the assistant that proposed it.
CREATE TABLE change_request (
    id              TEXT PRIMARY KEY,
    integration_id  TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('deploy', 'play', 'stop')),
    version         INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL CHECK (status IN ('pending', 'executed', 'failed', 'rejected', 'stale')),
    title           TEXT NOT NULL,
    rationale       TEXT NOT NULL,
    payload_hash    TEXT NOT NULL,
    assumed_version INTEGER NOT NULL,
    assumed_desired TEXT NOT NULL,
    review          TEXT NOT NULL,
    session_id      TEXT NOT NULL DEFAULT '',
    tool_use_id     TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    decided_at      INTEGER NOT NULL DEFAULT 0,
    outcome         TEXT NOT NULL DEFAULT ''
);

CREATE INDEX change_request_created ON change_request (created_at);

-- One line per tool call of the assistant and per decision on a change
-- request. Never a message text, a source or a tool argument.
CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    at          INTEGER NOT NULL,
    kind        TEXT NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    tool        TEXT NOT NULL DEFAULT '',
    tier        TEXT NOT NULL DEFAULT '',
    change_id   TEXT NOT NULL DEFAULT '',
    outcome     TEXT NOT NULL,
    duration_ms INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX audit_log_at ON audit_log (at);
