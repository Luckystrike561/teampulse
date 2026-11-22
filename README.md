# teampulse

A small web app that watches the GitHub pull requests of your repositories and answers three questions every morning:

- **Who should I check in with?** People with no pull request, review, comment or commit for N working days.
- **What is stuck, and on whom?** Open pull requests waiting on the same thing for too long, with the reason: no reviewer, waiting for review, CI failing, changes requested, approved but not merged.
- **How does each person work?** A ranking of every contributor per metric over 7, 30 or 90 days, and a page per person comparing their habits with the median, so good workflows can be shared.

Every page can be narrowed to one repository with the picker in the top bar, and the **Repositories** page lists each repository with its open, merged and stuck pull requests and its contributors.

Built with Go, [templ](https://templ.guide) and [htmx](https://htmx.org). Data lives in SQLite, so pages never call GitHub.

## How it works

```mermaid
flowchart LR
    GH[GitHub GraphQL] -->|search, a week at a time| C[collector]
    WH[GitHub webhooks] -->|signed delivery| W[webhook] -->|refetch one PR| C
    C --> DB[(SQLite)]
    DB --> I[insight: phases, blockers, stats]
    I --> UI[web: templ + htmx]
```

- The **collector** searches `is:pr <scope> updated:<from>..<to>` one week at a time (GitHub caps a search at 1,000 results) and stores each pull request with its timeline: ready for review, review requests, reviews and their comments, conversation comments, commits, merge, and the CI state of the head commit. The first run reads `history_days` back. Later runs resume where the previous one stopped, every `sync.interval` or when **Sync now** is pressed.
- With `scope: viewer`, the collector asks GitHub at the start of every sync which repositories the token can reach. It syncs `user:<you>`, one `org:<name>` per organization you belong to, and a `repo:<owner/name>` for each remaining repository you own or collaborate on. Every scope keeps its own sync progress, so a newly discovered repository gets a full history backfill while known ones resume where they stopped.
- The **webhook** (optional) refetches the one pull request a `pull_request`, `pull_request_review`, `pull_request_review_comment`, `issue_comment` or `check_suite` delivery is about, so pages stay current between syncs.
- **insight** is pure Go over the stored pull requests: phases of a pull request, what an open one waits for, per-person and per-repository stats, ranking, medians and check-ins.

### Metrics

| Metric | Definition |
|---|---|
| Merged | Their pull requests merged in the window |
| Cycle time | Median time from opening to merge |
| PR size | Median added plus deleted lines of the pull requests they opened |
| Reviews | Reviews submitted on someone else's pull request |
| Review response | Median time from being asked for a review to submitting one |
| Review comments | Comments inside reviews and on diff lines |
| Commits | Commits on pull requests, by commit author |
| Active days | Days with any of the above |
| Phases (per PR) | Draft, wait for first review, review rounds, author response to change requests, approved until merge |

A pull request's blocker is decided in this order: draft, CI failing, changes requested after the last push, pending reviewers, approved after the last push, otherwise nobody was asked to review.

### Limits

- Only pull request activity counts. Commits pushed straight to a branch without a pull request, issue work and anything outside GitHub are invisible, so a quiet person may simply be busy elsewhere. Use the check-in list as a prompt to talk, not as a verdict.
- Each pull request reads its first 100 timeline items and 50 comments per review.
- GitHub records a reply in a review thread as a review, so heavy thread discussions raise the review count.
- Review requests to a team show the team slug as the reviewer.

## Running it

Requirements: Go 1.27 and a GitHub token that can read the repositories (a fine-grained token with read access to pull requests, contents and metadata, or `gh auth token`).

```sh
export TEAMPULSE_GITHUB_TOKEN="$(gh auth token)"
export TEAMPULSE_GITHUB_SCOPE="org:acme"
go run ./cmd/teampulse
```

Open <http://localhost:8080>. The first sync of an org with a few hundred pull requests takes under a minute.

With Docker:

```sh
docker build -t teampulse .
docker run -p 8080:8080 -v teampulse-data:/data \
  -e TEAMPULSE_GITHUB_TOKEN="$(gh auth token)" \
  -e TEAMPULSE_GITHUB_SCOPE="org:acme" \
  teampulse
```

## Configuration

Settings come from an optional YAML file (`-config teampulse.yaml`, see [teampulse.example.yaml](teampulse.example.yaml)) and `TEAMPULSE_*` environment variables, which win. Nested keys join with `_`: `team.quiet_working_days` is `TEAMPULSE_TEAM_QUIET_WORKING_DAYS`.

| Key | Default | Meaning |
|---|---|---|
| `github.token` / `github.token_file` | required | Token, or a file holding it |
| `github.scope` | required | Search qualifiers selecting pull requests, such as `org:acme` or `repo:acme/api repo:acme/web`, kept as one search. `viewer` syncs every repository the token's user owns, collaborates on or reaches through an organization |
| `github.endpoint` | `https://api.github.com/graphql` | GraphQL endpoint, for GitHub Enterprise Server |
| `team.members` | everyone active in scope | Logins tracked (space separated in the environment). Bots are always left out |
| `team.quiet_working_days` | `3` | Working days without activity before someone is listed for a check-in |
| `team.stuck_after` | `24h` | How long a pull request waits on the same thing before it is listed as stuck |
| `sync.interval` | `15m` | Time between syncs |
| `sync.history_days` | `90` | How far back the first sync reads |
| `server.listen_address` | `:8080` | Address to listen on |
| `server.webhook_secret` / `server.webhook_secret_file` | disabled | Enables `POST /webhook` with this secret |
| `database.path` | `teampulse.db` | SQLite database file |

### Webhook

Add an organization (or repository) webhook pointing at `https://<host>/webhook`, content type `application/json`, with the secret from `server.webhook_secret`, and select the events *Pull requests*, *Pull request reviews*, *Pull request review comments*, *Issue comments* and *Check suites*. Deliveries with a wrong signature are refused with `401`.

## Development

```sh
just generate   # templ, sqlc and mocks
just test       # go test -race ./...
just lint       # golangci-lint
just run        # uses `gh auth token` when TEAMPULSE_GITHUB_TOKEN is unset
```

templ, sqlc and mockgen are Go tool dependencies (`go tool templ`), so no separate install is needed. Generated code (`*_templ.go`, `internal/store/db`, `*_mock.go`) is committed and CI checks it is current.

| Path | Role |
|---|---|
| `cmd/teampulse` | Wiring only |
| `internal/config` | Viper config, defaults and validation |
| `internal/github` | GraphQL client and mapping to the model |
| `internal/collector` | Incremental sync and webhook refreshes |
| `internal/store` | SQLite through sqlc (`queries/`, `migrations/`) |
| `internal/insight` | Phases, blockers, stats, ranking, check-ins |
| `internal/web` | Handlers, templ pages, vendored htmx |
| `internal/webhook` | Signature check and event routing |
