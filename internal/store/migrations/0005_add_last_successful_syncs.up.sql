-- No row is made for the syncs already done: nothing stored tells whether
-- the last one completed for every scope.
CREATE TABLE last_successful_syncs (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    finished_at INTEGER NOT NULL
);
