-- Slice 4: scaling bounds, rollouts, the scaling class of a version, and
-- change requests that scale. Times as in 0001.

-- The bounds within which an integration may be scaled; 0 is not set, which
-- means the default of its class (1..1 for a singleton, 1..5 otherwise).
ALTER TABLE integration ADD COLUMN min_replicas INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN max_replicas INTEGER NOT NULL DEFAULT 0;

-- The last rollout of the integration: rollout_to is 0 when there is none.
-- rollout_from is 0 for a first version.
ALTER TABLE integration ADD COLUMN rollout_from INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN rollout_to INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN rollout_phase TEXT NOT NULL DEFAULT '';
ALTER TABLE integration ADD COLUMN rollout_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE integration ADD COLUMN rollout_started_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN rollout_ended_at INTEGER NOT NULL DEFAULT 0;

-- The scaling class of a version, read from its graph: '' while it is not
-- known (a version derived before slice 4), 'singleton' or 'scalable'.
-- scaling_reason names, for a singleton, the flow and step that make it one.
ALTER TABLE version ADD COLUMN scaling TEXT NOT NULL DEFAULT '';
ALTER TABLE version ADD COLUMN scaling_reason TEXT NOT NULL DEFAULT '';

-- A change request may scale: kind 'scale', with the replicas it sets and
-- those it assumes. SQLite cannot change a CHECK, so the table is made again.
CREATE TABLE change_request_new (
    id               TEXT PRIMARY KEY,
    integration_id   TEXT NOT NULL,
    kind             TEXT NOT NULL CHECK (kind IN ('deploy', 'play', 'stop', 'scale')),
    version          INTEGER NOT NULL DEFAULT 0,
    replicas         INTEGER NOT NULL DEFAULT 0,
    status           TEXT NOT NULL CHECK (status IN ('pending', 'executed', 'failed', 'rejected', 'stale')),
    title            TEXT NOT NULL,
    rationale        TEXT NOT NULL,
    payload_hash     TEXT NOT NULL,
    assumed_version  INTEGER NOT NULL,
    assumed_desired  TEXT NOT NULL,
    assumed_replicas INTEGER NOT NULL DEFAULT 0,
    review           TEXT NOT NULL,
    session_id       TEXT NOT NULL DEFAULT '',
    tool_use_id      TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    decided_at       INTEGER NOT NULL DEFAULT 0,
    outcome          TEXT NOT NULL DEFAULT ''
);

INSERT INTO change_request_new (id, integration_id, kind, version, status, title, rationale, payload_hash,
        assumed_version, assumed_desired, review, session_id, tool_use_id, created_at, decided_at, outcome)
    SELECT id, integration_id, kind, version, status, title, rationale, payload_hash,
        assumed_version, assumed_desired, review, session_id, tool_use_id, created_at, decided_at, outcome
    FROM change_request;

DROP TABLE change_request;
ALTER TABLE change_request_new RENAME TO change_request;
CREATE INDEX change_request_created ON change_request (created_at);
