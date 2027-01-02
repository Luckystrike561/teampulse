-- name: GetLastSuccessfulSync :one
SELECT finished_at FROM last_successful_syncs;

-- name: UpsertLastSuccessfulSync :exec
INSERT INTO last_successful_syncs (id, finished_at) VALUES (1, sqlc.arg(finished_at))
ON CONFLICT (id) DO UPDATE SET finished_at = excluded.finished_at;
