-- Slice 1: integrations, their versions, cumulative counts and rollups.
-- Times are integers: milliseconds since the Unix epoch, UTC. Minutes are
-- seconds since the epoch at the start of the minute. Zero means never.

CREATE TABLE integration (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    desired_state    TEXT NOT NULL CHECK (desired_state IN ('running', 'stopped')),
    desired_replicas INTEGER NOT NULL CHECK (desired_replicas >= 1),
    version          INTEGER NOT NULL,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

CREATE TABLE version (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    number         INTEGER NOT NULL,
    source         TEXT NOT NULL,
    sha256         TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    PRIMARY KEY (integration_id, number)
);

CREATE TABLE flow_total (
    integration_id    TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    version           INTEGER NOT NULL,
    flow_id           TEXT NOT NULL,
    processed         INTEGER NOT NULL,
    failed            INTEGER NOT NULL,
    last_processed_at INTEGER NOT NULL,
    last_failed_at    INTEGER NOT NULL,
    PRIMARY KEY (integration_id, version, flow_id)
);

CREATE TABLE stat_rollup (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    flow_id        TEXT NOT NULL,
    minute         INTEGER NOT NULL,
    processed      INTEGER NOT NULL,
    failed         INTEGER NOT NULL,
    PRIMARY KEY (integration_id, flow_id, minute)
);

CREATE INDEX stat_rollup_minute ON stat_rollup (minute);

CREATE TABLE stat_gauge (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    minute         INTEGER NOT NULL,
    in_flight_max  INTEGER NOT NULL,
    PRIMARY KEY (integration_id, minute)
);

CREATE INDEX stat_gauge_minute ON stat_gauge (minute);

CREATE TABLE counter_checkpoint (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    instance_id    TEXT NOT NULL,
    flow_id        TEXT NOT NULL,
    run_started_at INTEGER NOT NULL,
    completed      INTEGER NOT NULL,
    failed         INTEGER NOT NULL,
    PRIMARY KEY (integration_id, instance_id, flow_id)
);
