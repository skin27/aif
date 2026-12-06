-- Slice 6: users, their sessions and personal access tokens, and who owns,
-- made, asked for and decided what. Times as in 0001. What was made before
-- slice 6 was made by the user 'local', as it is in open mode.

-- A user as of their last sign-in. role is the highest role they had then
-- (each role includes those before it), '' for none.
CREATE TABLE auth_user (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    email        TEXT NOT NULL DEFAULT '',
    role         TEXT NOT NULL DEFAULT '',
    signed_in_at INTEGER NOT NULL DEFAULT 0
);

-- A browser's session. Only the SHA-256 of the cookie's value is kept, so
-- that the database does not hold what signs a browser in. A session is not
-- extended: it ends at expires_at, or when it is deleted.
CREATE TABLE auth_session (
    id_hash    TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL,
    role       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE INDEX auth_session_expires ON auth_session (expires_at);

-- A personal access token. Only the SHA-256 of its value is kept. role is the
-- highest role it was made with; what it may do is bounded by its user's role.
CREATE TABLE auth_token (
    id           TEXT PRIMARY KEY,
    hash         TEXT NOT NULL UNIQUE,
    user_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    role         TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX auth_token_user ON auth_token (user_id, created_at);

-- Whose conversation: kind 'user' with its owner, or 'sentinel' (a run of
-- the sentinel, owned by no user: owner_id '').
ALTER TABLE chat_session ADD COLUMN kind TEXT NOT NULL DEFAULT 'user';
ALTER TABLE chat_session ADD COLUMN owner_id TEXT NOT NULL DEFAULT 'local';
ALTER TABLE chat_session ADD COLUMN owner_name TEXT NOT NULL DEFAULT 'local';

CREATE INDEX chat_session_owner ON chat_session (kind, owner_id, updated_at);

-- Who proposed a change: the assistant in a conversation of a user, the
-- sentinel (no user) or a client of the MCP endpoint with a user's token.
-- Who decided it: '' while it is pending.
ALTER TABLE change_request ADD COLUMN requested_by_kind TEXT NOT NULL DEFAULT 'assistant';
ALTER TABLE change_request ADD COLUMN requested_by_id TEXT NOT NULL DEFAULT 'local';
ALTER TABLE change_request ADD COLUMN requested_by_name TEXT NOT NULL DEFAULT 'local';
ALTER TABLE change_request ADD COLUMN decided_by_id TEXT NOT NULL DEFAULT '';
ALTER TABLE change_request ADD COLUMN decided_by_name TEXT NOT NULL DEFAULT '';

UPDATE change_request SET decided_by_id = 'local', decided_by_name = 'local' WHERE status <> 'pending';

-- On whose behalf a note was written (a name, for people) and a version made.
ALTER TABLE note ADD COLUMN by_id TEXT NOT NULL DEFAULT 'local';
ALTER TABLE note ADD COLUMN by_name TEXT NOT NULL DEFAULT 'local';
ALTER TABLE version ADD COLUMN by_id TEXT NOT NULL DEFAULT 'local';
ALTER TABLE version ADD COLUMN by_name TEXT NOT NULL DEFAULT 'local';

-- Who an audited call was for, and with which token ('' for none).
ALTER TABLE audit_log ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_log ADD COLUMN token_id TEXT NOT NULL DEFAULT '';
