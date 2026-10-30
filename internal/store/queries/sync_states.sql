-- name: GetSyncState :one
SELECT * FROM sync_states WHERE scope = sqlc.arg(scope);

-- name: UpsertSyncState :exec
INSERT INTO sync_states (scope, synced_until) VALUES (sqlc.arg(scope), sqlc.arg(synced_until))
ON CONFLICT (scope) DO UPDATE SET synced_until = excluded.synced_until;
