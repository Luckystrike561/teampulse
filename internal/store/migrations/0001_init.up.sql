CREATE TABLE IF NOT EXISTS pull_requests (
    id            TEXT    PRIMARY KEY,
    repo          TEXT    NOT NULL,
    number        INTEGER NOT NULL,
    title         TEXT    NOT NULL,
    url           TEXT    NOT NULL,
    author        TEXT    NOT NULL,
    state         TEXT    NOT NULL,
    checks        TEXT    NOT NULL,
    is_draft      INTEGER NOT NULL,
    additions     INTEGER NOT NULL,
    deletions     INTEGER NOT NULL,
    changed_files INTEGER NOT NULL,
    created_at    INTEGER NOT NULL,
    ready_at      INTEGER NOT NULL,
    merged_at     INTEGER NOT NULL,
    closed_at     INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS pull_requests_updated_at ON pull_requests (updated_at);
CREATE UNIQUE INDEX IF NOT EXISTS pull_requests_repo_number ON pull_requests (repo, number);

CREATE TABLE IF NOT EXISTS pull_request_events (
    pull_request_id TEXT    NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    at              INTEGER NOT NULL,
    kind            TEXT    NOT NULL,
    actor           TEXT    NOT NULL,
    subject         TEXT    NOT NULL,
    PRIMARY KEY (pull_request_id, position)
);

CREATE TABLE IF NOT EXISTS pull_request_reviewers (
    pull_request_id TEXT NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    login           TEXT NOT NULL,
    PRIMARY KEY (pull_request_id, login)
);

CREATE TABLE IF NOT EXISTS sync_states (
    scope        TEXT    PRIMARY KEY,
    synced_until INTEGER NOT NULL
);
