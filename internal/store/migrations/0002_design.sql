-- Slice 2: what a version is made of besides its source, drafts, notes, and
-- the in-flight gauge of each flow. Times as in 0001.

-- Who made a version and what they said. Versions of slice 1 were made by a
-- person, with nothing said.
ALTER TABLE version ADD COLUMN author TEXT NOT NULL DEFAULT 'human';
ALTER TABLE version ADD COLUMN message TEXT NOT NULL DEFAULT '';

-- What the workbench made of the source, filled in once: derived is 0 until
-- then (versions of slice 1 start so). parsed says whether the source
-- parses; when it does not, the canonical forms and the graph are empty.
-- graph is the JSON of the graph; entry_flows a JSON array of flow ids.
ALTER TABLE version ADD COLUMN derived INTEGER NOT NULL DEFAULT 0;
ALTER TABLE version ADD COLUMN parsed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE version ADD COLUMN canonical_text TEXT NOT NULL DEFAULT '';
ALTER TABLE version ADD COLUMN canonical_json TEXT NOT NULL DEFAULT '';
ALTER TABLE version ADD COLUMN graph TEXT NOT NULL DEFAULT '';
ALTER TABLE version ADD COLUMN flow_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE version ADD COLUMN entry_flows TEXT NOT NULL DEFAULT '[]';
-- counts_all: every flow of the version counts for the integration, not
-- only its entry flows, because it was counted before its structure was
-- known (a version of slice 1 that ran). Counts never go down.
ALTER TABLE version ADD COLUMN counts_all INTEGER NOT NULL DEFAULT 0;

-- At most one draft per integration, kept until it is saved or discarded.
-- validation is its JSON.
CREATE TABLE draft (
    integration_id TEXT PRIMARY KEY REFERENCES integration (id) ON DELETE CASCADE,
    base_version   INTEGER NOT NULL,
    source         TEXT NOT NULL,
    parsed         INTEGER NOT NULL,
    canonical_text TEXT NOT NULL,
    canonical_json TEXT NOT NULL,
    graph          TEXT NOT NULL,
    flow_count     INTEGER NOT NULL,
    entry_flows    TEXT NOT NULL,
    validation     TEXT NOT NULL,
    updated_at     INTEGER NOT NULL
);

-- One note per target: the integration (flow and step empty), a flow (step
-- empty) or a step.
CREATE TABLE note (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    flow_id        TEXT NOT NULL,
    step_id        TEXT NOT NULL,
    markdown       TEXT NOT NULL,
    author         TEXT NOT NULL CHECK (author IN ('human', 'ai')),
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (integration_id, flow_id, step_id)
);

CREATE TABLE stat_flow_gauge (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    flow_id        TEXT NOT NULL,
    minute         INTEGER NOT NULL,
    in_flight_max  INTEGER NOT NULL,
    PRIMARY KEY (integration_id, flow_id, minute)
);

CREATE INDEX stat_flow_gauge_minute ON stat_flow_gauge (minute);

-- What an integration processed per minute, counted as its counters are
-- when the minute is counted (the flows that count for the version that
-- ran), so that a deploy never changes a minute that is past.
CREATE TABLE stat_integration_rollup (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    minute         INTEGER NOT NULL,
    processed      INTEGER NOT NULL,
    failed         INTEGER NOT NULL,
    PRIMARY KEY (integration_id, minute)
);

CREATE INDEX stat_integration_rollup_minute ON stat_integration_rollup (minute);

-- Slice 1 counted an integration over all its flows: its minutes stay as
-- they were shown.
INSERT INTO stat_integration_rollup (integration_id, minute, processed, failed)
    SELECT integration_id, minute, SUM(processed), SUM(failed) FROM stat_rollup GROUP BY integration_id, minute;
