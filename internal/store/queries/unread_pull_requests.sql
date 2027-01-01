-- name: ListUnreadPullRequests :many
SELECT repo, number FROM unread_pull_requests
ORDER BY position;

-- name: UpsertUnreadPullRequest :exec
INSERT OR REPLACE INTO unread_pull_requests (repo, number)
VALUES (sqlc.arg(repo), sqlc.arg(number));

-- name: DeleteUnreadPullRequest :exec
DELETE FROM unread_pull_requests WHERE repo = sqlc.arg(repo) AND number = sqlc.arg(number);
