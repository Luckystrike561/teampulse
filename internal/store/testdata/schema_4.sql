BEGIN TRANSACTION;
PRAGMA user_version = 4;
CREATE TABLE pull_request_events (
    pull_request_id TEXT    NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    at              INTEGER NOT NULL,
    kind            TEXT    NOT NULL,
    actor           TEXT    NOT NULL,
    subject         TEXT    NOT NULL, reviewed_code TEXT NOT NULL DEFAULT 'unspecified',
    PRIMARY KEY (pull_request_id, position)
);
INSERT INTO "pull_request_events" VALUES('PR_1',0,1791190800,'commit','fictional-cy','','unspecified');
INSERT INTO "pull_request_events" VALUES('PR_2',0,1791194400,'reviewed','fictional-cy','APPROVED','current');
INSERT INTO "pull_request_events" VALUES('PR_2',1,1791208800,'merged','fictional-ann','','unspecified');
CREATE TABLE pull_request_reviewers (
    pull_request_id TEXT NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    login           TEXT NOT NULL,
    PRIMARY KEY (pull_request_id, login)
);
INSERT INTO "pull_request_reviewers" VALUES('PR_1','fictional-ann');
CREATE TABLE pull_requests (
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
INSERT INTO "pull_requests" VALUES('PR_1','fictional-orchard/harvest',1,'Open','https://github.com/fictional-orchard/harvest/pull/1','fictional-cy','open','pending',0,0,0,0,1791190800,1791190800,0,0,1791190800);
INSERT INTO "pull_requests" VALUES('PR_2','fictional-orchard/harvest',2,'Merged','https://github.com/fictional-orchard/harvest/pull/2','fictional-ann','merged','success',0,3,1,1,1791190800,1791190800,1791208800,1791208800,1791208800);
CREATE TABLE scope_histories (
    scope        TEXT    PRIMARY KEY,
    since        INTEGER NOT NULL,
    until        INTEGER NOT NULL,
    is_caught_up INTEGER NOT NULL,
    is_listed    INTEGER NOT NULL
);
INSERT INTO "scope_histories" VALUES('org:fictional-orchard',1783436400,1791216000,1,1);
INSERT INTO "scope_histories" VALUES('user:fictional-cy',1791211500,1791214200,0,1);
CREATE TABLE sync_states (
    scope        TEXT    PRIMARY KEY,
    synced_until INTEGER NOT NULL
);
INSERT INTO "sync_states" VALUES('org:fictional-orchard',1791216000);
INSERT INTO "sync_states" VALUES('user:fictional-cy',1791214200);
CREATE TABLE unread_pull_requests (
    position INTEGER PRIMARY KEY,
    repo     TEXT    NOT NULL,
    number   INTEGER NOT NULL,
    UNIQUE (repo, number)
);
INSERT INTO "unread_pull_requests" VALUES(1,'fictional-orchard/harvest',3);
CREATE INDEX pull_requests_updated_at ON pull_requests (updated_at);
CREATE UNIQUE INDEX pull_requests_repo_number ON pull_requests (repo, number);
COMMIT;
