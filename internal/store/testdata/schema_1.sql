BEGIN TRANSACTION;
CREATE TABLE pull_request_events (
    pull_request_id TEXT    NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    at              INTEGER NOT NULL,
    kind            TEXT    NOT NULL,
    actor           TEXT    NOT NULL,
    subject         TEXT    NOT NULL,
    PRIMARY KEY (pull_request_id, position)
);
INSERT INTO "pull_request_events" VALUES('PR_1',0,1791190800,'commit','cy','');
INSERT INTO "pull_request_events" VALUES('PR_1',1,1791208800,'reviewed','bob','CHANGES_REQUESTED');
INSERT INTO "pull_request_events" VALUES('PR_2',0,1791190800,'commit','cy','');
INSERT INTO "pull_request_events" VALUES('PR_2',1,1791194400,'review_requested','cy','ann');
INSERT INTO "pull_request_events" VALUES('PR_2',2,1791194400,'review_requested','cy','bob');
INSERT INTO "pull_request_events" VALUES('PR_3',0,1791205200,'reviewed','bob','APPROVED');
INSERT INTO "pull_request_events" VALUES('PR_3',1,1791219600,'merged','ann','');
CREATE TABLE pull_request_reviewers (
    pull_request_id TEXT NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    login           TEXT NOT NULL,
    PRIMARY KEY (pull_request_id, login)
);
INSERT INTO "pull_request_reviewers" VALUES('PR_2','ann');
INSERT INTO "pull_request_reviewers" VALUES('PR_2','bob');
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
INSERT INTO "pull_requests" VALUES('PR_1','acme/api',1,'Changes requested','https://github.com/acme/api/pull/1','cy','open','success',0,3,1,1,1791190800,1791190800,0,0,1791219600);
INSERT INTO "pull_requests" VALUES('PR_2','acme/api',2,'Waiting for review','https://github.com/acme/api/pull/2','cy','open','success',0,3,1,1,1791190800,1791190800,0,0,1791219600);
INSERT INTO "pull_requests" VALUES('PR_3','acme/api',3,'Merged','https://github.com/acme/api/pull/3','ann','merged','success',0,3,1,1,1791190800,1791190800,1791219600,1791219600,1791219600);
CREATE TABLE sync_states (
    scope        TEXT    PRIMARY KEY,
    synced_until INTEGER NOT NULL
);
INSERT INTO "sync_states" VALUES('org:acme',1791223200);
CREATE INDEX pull_requests_updated_at ON pull_requests (updated_at);
CREATE UNIQUE INDEX pull_requests_repo_number ON pull_requests (repo, number);
PRAGMA user_version = 1;
COMMIT;
