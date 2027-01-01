-- name: ListListedScopeHistories :many
SELECT h.*, CAST(COALESCE(s.synced_until, 0) AS INTEGER) AS synced_until
FROM scope_histories h
LEFT JOIN sync_states s ON s.scope = h.scope
WHERE h.is_listed = 1
ORDER BY h.scope;

-- name: GetScopeHistory :one
SELECT h.*, CAST(COALESCE(s.synced_until, 0) AS INTEGER) AS synced_until
FROM scope_histories h
LEFT JOIN sync_states s ON s.scope = h.scope
WHERE h.scope = sqlc.arg(scope);

-- name: UpsertScopeHistory :exec
INSERT INTO scope_histories (scope, since, until, is_caught_up, is_listed)
VALUES (sqlc.arg(scope), sqlc.arg(since), sqlc.arg(until), sqlc.arg(is_caught_up), 1)
ON CONFLICT (scope) DO UPDATE SET
    since = excluded.since,
    until = excluded.until,
    is_caught_up = excluded.is_caught_up;

-- name: UpdateScopesAsUnlisted :exec
UPDATE scope_histories SET is_listed = 0;

-- name: UpsertListedScope :exec
INSERT INTO scope_histories (scope, since, until, is_caught_up, is_listed)
VALUES (sqlc.arg(scope), 0, 0, 0, 1)
ON CONFLICT (scope) DO UPDATE SET is_listed = 1;
