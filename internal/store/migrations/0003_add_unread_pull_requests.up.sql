CREATE TABLE unread_pull_requests (
    position INTEGER PRIMARY KEY,
    repo     TEXT    NOT NULL,
    number   INTEGER NOT NULL,
    UNIQUE (repo, number)
);

-- Earlier versions stored at most 100 timeline items and no sign that more
-- existed, so every open pull request is read again once.
INSERT INTO unread_pull_requests (repo, number)
SELECT repo, number FROM pull_requests WHERE state = 'open' ORDER BY repo, number;
