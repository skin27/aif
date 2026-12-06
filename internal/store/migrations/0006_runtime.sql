-- Slice 6, runtime and automation: the capabilities of versions and drafts,
-- autoscaling, and the sentinel. Times as in 0001.

-- The manifest of a version or a draft as DIF's validation reports it: a
-- JSON array of capabilities (flow, step, kind, target, dynamic). '' while it
-- is not known: a version made before slice 6 has it derived when first
-- needed.
ALTER TABLE version ADD COLUMN capabilities TEXT NOT NULL DEFAULT '';
ALTER TABLE draft ADD COLUMN capabilities TEXT NOT NULL DEFAULT '';

-- Autoscaling of an integration, off until a person turns it on. disabled_*
-- say why the Factory turned it off ('' cause: it did not), and by whom;
-- step_* are the last step the autoscaler took (step_at 0: none).
ALTER TABLE integration ADD COLUMN autoscale_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN autoscale_target INTEGER NOT NULL DEFAULT 10;
ALTER TABLE integration ADD COLUMN autoscale_cooldown INTEGER NOT NULL DEFAULT 60;
ALTER TABLE integration ADD COLUMN autoscale_disabled_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN autoscale_disabled_cause TEXT NOT NULL DEFAULT '';
ALTER TABLE integration ADD COLUMN autoscale_disabled_by_id TEXT NOT NULL DEFAULT '';
ALTER TABLE integration ADD COLUMN autoscale_disabled_by_name TEXT NOT NULL DEFAULT '';
ALTER TABLE integration ADD COLUMN autoscale_step_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN autoscale_step_from INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN autoscale_step_to INTEGER NOT NULL DEFAULT 0;
ALTER TABLE integration ADD COLUMN autoscale_step_reason TEXT NOT NULL DEFAULT '';

-- The sentinel's schedule: one row, absent until it is first set (off, every
-- 15 minutes). next_run_at is 0 while it is off.
CREATE TABLE sentinel_settings (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    enabled          INTEGER NOT NULL,
    interval_minutes INTEGER NOT NULL,
    next_run_at      INTEGER NOT NULL DEFAULT 0
);

-- The runs of the sentinel. session_id is the conversation a run made ('' for
-- none); it marks that conversation as the sentinel's. ended_at is 0 while it
-- runs. integrations and changes are JSON arrays of ids.
CREATE TABLE sentinel_run (
    id           TEXT PRIMARY KEY,
    started_at   INTEGER NOT NULL,
    ended_at     INTEGER NOT NULL DEFAULT 0,
    session_id   TEXT NOT NULL DEFAULT '',
    result       TEXT NOT NULL DEFAULT '',
    detail       TEXT NOT NULL DEFAULT '',
    integrations TEXT NOT NULL DEFAULT '[]',
    notes        INTEGER NOT NULL DEFAULT 0,
    changes      TEXT NOT NULL DEFAULT '[]'
);

CREATE INDEX sentinel_run_started ON sentinel_run (started_at);
CREATE INDEX sentinel_run_session ON sentinel_run (session_id);

-- The notes the sentinel wrote, as they were when it wrote them: a note is
-- still the sentinel's when its updated_at is the one here, as any later
-- write moves it.
CREATE TABLE sentinel_note (
    integration_id TEXT NOT NULL REFERENCES integration (id) ON DELETE CASCADE,
    flow_id        TEXT NOT NULL,
    step_id        TEXT NOT NULL,
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (integration_id, flow_id, step_id)
);
