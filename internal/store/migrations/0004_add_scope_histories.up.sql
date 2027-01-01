-- No row is made for the scopes already synced: nothing tells where their
-- history starts, and the sync that follows records what it reads itself.
CREATE TABLE scope_histories (
    scope        TEXT    PRIMARY KEY,
    since        INTEGER NOT NULL,
    until        INTEGER NOT NULL,
    is_caught_up INTEGER NOT NULL,
    is_listed    INTEGER NOT NULL
);
