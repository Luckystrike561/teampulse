-- name: ListPullRequestsUpdatedSince :many
SELECT * FROM pull_requests
WHERE updated_at >= sqlc.arg(since) OR state = 'open'
ORDER BY created_at, id;

-- name: ListEventsOfPullRequestsUpdatedSince :many
SELECT e.* FROM pull_request_events e
JOIN pull_requests p ON p.id = e.pull_request_id
WHERE p.updated_at >= sqlc.arg(since) OR p.state = 'open'
ORDER BY e.pull_request_id, e.position;

-- name: ListReviewersOfOpenPullRequests :many
SELECT r.* FROM pull_request_reviewers r
JOIN pull_requests p ON p.id = r.pull_request_id
WHERE p.state = 'open'
ORDER BY r.pull_request_id, r.login;

-- name: ListOpenPullRequestsMissingReviewedCode :many
SELECT DISTINCT p.repo, p.number FROM pull_requests p
JOIN pull_request_events e ON e.pull_request_id = p.id
WHERE p.state = 'open' AND e.kind = 'reviewed' AND e.reviewed_code = 'unspecified'
ORDER BY p.repo, p.number;

-- name: ListOpenPullRequestIDs :many
SELECT id FROM pull_requests
WHERE state = 'open'
ORDER BY id;

-- name: UpdateOpenPullRequestChecks :exec
UPDATE pull_requests SET checks = sqlc.arg(checks)
WHERE id = sqlc.arg(id) AND state = 'open';

-- name: UpsertPullRequest :exec
INSERT INTO pull_requests (
    id, repo, number, title, url, author, state, checks, is_draft,
    additions, deletions, changed_files,
    created_at, ready_at, merged_at, closed_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(repo), sqlc.arg(number), sqlc.arg(title), sqlc.arg(url),
    sqlc.arg(author), sqlc.arg(state), sqlc.arg(checks), sqlc.arg(is_draft),
    sqlc.arg(additions), sqlc.arg(deletions), sqlc.arg(changed_files),
    sqlc.arg(created_at), sqlc.arg(ready_at), sqlc.arg(merged_at),
    sqlc.arg(closed_at), sqlc.arg(updated_at)
)
ON CONFLICT (id) DO UPDATE SET
    title = excluded.title,
    url = excluded.url,
    state = excluded.state,
    checks = excluded.checks,
    is_draft = excluded.is_draft,
    additions = excluded.additions,
    deletions = excluded.deletions,
    changed_files = excluded.changed_files,
    ready_at = excluded.ready_at,
    merged_at = excluded.merged_at,
    closed_at = excluded.closed_at,
    updated_at = excluded.updated_at;

-- name: DeletePullRequestEvents :exec
DELETE FROM pull_request_events WHERE pull_request_id = sqlc.arg(pull_request_id);

-- name: CreatePullRequestEvent :exec
INSERT INTO pull_request_events (pull_request_id, position, at, kind, actor, subject, reviewed_code)
VALUES (
    sqlc.arg(pull_request_id), sqlc.arg(position), sqlc.arg(at), sqlc.arg(kind),
    sqlc.arg(actor), sqlc.arg(subject), sqlc.arg(reviewed_code)
);

-- name: DeletePullRequestReviewers :exec
DELETE FROM pull_request_reviewers WHERE pull_request_id = sqlc.arg(pull_request_id);

-- name: CreatePullRequestReviewer :exec
INSERT INTO pull_request_reviewers (pull_request_id, login)
VALUES (sqlc.arg(pull_request_id), sqlc.arg(login));
