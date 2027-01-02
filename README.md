# teampulse

A small web app that watches the GitHub pull requests of your repositories and answers three questions every morning:

- **Who should I check in with?** People with no pull request, review, comment or commit for N working days.
- **What is stuck, and on whom?** Open pull requests waiting on the same thing for too long, with the reason: review not requested, waiting for review, CI failing, changes requested, approved but not merged. A pull request nobody was asked to review stays in the list but is not counted as stuck, since asking is its author's next step.
- **How does each person work?** A ranking of every contributor per metric over 7, 30 or 90 days with the change since the window before, and a page per person comparing their speed, quality, reviews and workload with the median, so good workflows can be shared and slowdowns caught early.
- **Who reviews whom?** Reviewer and author pairs, and a bus factor per repository, to spot knowledge silos.

Every page can be narrowed to one repository with the picker in the top bar, and the **Repositories** page lists each repository with its open, merged and stuck pull requests, its contributors and a sparkline of its activity.

Charts are server-rendered SVG, so they need no JavaScript. Hover a column, point or cell for its numbers.

- **Today** adds team stats (median cycle time and first review wait, and reviews with the change since the window before), a throughput chart of pull requests opened and merged per day, the weekly median cycle time, the age of open pull requests and what they wait on.
- **Contributors** shows when the team works, as a heatmap of actions by weekday and hour in `team.time_zone`.
- **The person page** charts their pull requests opened and merged and reviews given over the window, with their own weekday and hour heatmap.

The same answers are served to AI agents as [Model Context Protocol](https://modelcontextprotocol.io) tools at `/mcp`.

Built with Go, [templ](https://templ.guide) and [htmx](https://htmx.org). Data lives in SQLite, so pages never call GitHub.

## How it works

```mermaid
flowchart LR
    GH[GitHub GraphQL] -->|search, a week at a time| C[collector]
    WH[GitHub webhooks] -->|signed delivery| W[webhook] -->|refetch one PR| C
    C --> DB[(SQLite)]
    DB --> I[insight: phases, blockers, stats]
    I --> UI[web: templ + htmx]
    I --> MCP[mcpserver: MCP tools]
```

- The **collector** searches `is:pr <scope> updated:<from>..<to>` one week at a time (GitHub caps a search at 1,000 results) and stores each pull request with its timeline: ready for review, review requests, reviews and their comments, conversation comments, commits, merge, and the CI state of the head commit. A search returns the first 100 timeline items of each pull request. One with more is stored only once its whole timeline is read, on its own at the end of the same sync. The first run reads `history_days` back. Later runs resume where the previous one stopped, every `sync.interval` or when **Sync now** is pressed. A finishing check does not change the `updated` date of its pull request, so each sync ends by reading the CI state of the other open pull requests, 100 per query.
- **GitHub's rate limit** is shared by every token of your account (5,000 GraphQL points an hour), so teampulse spends it carefully. Each search first asks for a one-point count and only fetches when something changed, sized to what it found, so a quiet 15-minute sync costs a point per scope, plus one per 100 open pull requests for their CI state. A pull request with more than 100 timeline items costs one more point per 100 items each time it changes. It reads the budget GitHub reports with every reply and pauses once less than `github.rate_limit_reserve_percent` is left, leaving the rest to your other tools. When GitHub refuses a query anyway, it waits for the time GitHub asks for. A paused sync shows **Paused until** in the top bar and resumes where it stopped.
- A token GitHub rejects, or that lacks a permission, is a failure and not a pause: the top bar shows **Sync failed**, and the next sync tries again.
- With `scope: viewer`, the collector asks GitHub at the start of every sync which repositories the token can reach. It syncs `user:<you>`, one `org:<name>` per organization you belong to, and a `repo:<owner/name>` for each remaining repository you own or collaborate on. Every scope keeps its own sync progress, so a newly discovered repository gets a full history backfill while known ones resume where they stopped.
- The **webhook** (optional) refetches the one pull request a `pull_request`, `pull_request_review`, `pull_request_review_comment`, `issue_comment` or `check_suite` delivery is about, so pages stay current between syncs.
- **insight** is pure Go over the stored pull requests: phases of a pull request, what an open one waits for, per-person and per-repository stats, ranking, medians and check-ins.
- **mcpserver** exposes the insight as MCP tools over stateless streamable HTTP, optionally behind a bearer token.

### Metrics

| Metric | Definition |
|---|---|
| Merged | Their pull requests merged in the window |
| No rework | Share of their merged pull requests no review asked to change |
| Cycle time | Median time from opening to merge. The person page also shows the slowest 10% (90th percentile) |
| First review wait | Median time their merged pull requests waited for a first review by someone else. A team signal more than a personal one |
| Author response | Median time they took answering change requests, over merged pull requests that had some |
| PR size | Median added plus deleted lines of the pull requests they opened, and the share over 400 lines |
| Closed without merge | Their pull requests closed unmerged in the window |
| Reviews | Reviews submitted, split into approvals and change requests on others' pull requests |
| Silent approvals | Approvals on a pull request they left no line or conversation comment on (a review's summary text is not collected) |
| Reviews received | Reviews by other people on their pull requests |
| Review response | Median time from being asked for a review to submitting one |
| Review requests waiting | Summed age of the open review requests still waiting on them |
| Review comments | Comments inside reviews and on diff lines |
| Commits | Commits on pull requests, by commit author |
| Active days | Days with any of the above |
| Repositories | Repositories they were active in |
| Off-hours | Share of their activity on weekends or outside 8:00 to 20:00 in `team.time_zone`. Shown on the person page only, as a burnout signal |
| Trend | The same counts over the window just before, shown as `+2` or `−1`. Without [enough history](#trends-and-history) it is not shown, and the page says so |
| Bus factor (per repo) | Fewest contributors whose actions add up to half of the repository's |
| Activity buckets | Charts split the window into calendar days in `team.time_zone`, or weeks for windows over 31 days |
| Actions (heatmap, sparkline) | Pull requests opened and every timeline event a person is the actor of, bots left out |
| Phases (per PR) | Draft, wait for first review, review rounds, author response to change requests, approved until merge |

A pull request's blocker is decided in this order: draft, CI failing, changes requested, pending reviewers, approved, otherwise nobody was asked to review.

Only the latest verdict of each reviewer counts, and a comment review is not a verdict. A verdict, approval included, stops counting when it is dismissed, when that reviewer is asked to review again, or when the head commit is no longer the one they reviewed, whoever pushed, amended or rebased it.

After an upgrade from a version that did not record which commit was reviewed, a pull request with a verdict that may be outdated shows **unknown** until the first sync has read it again.

Versions up to v0.1.1 kept only the first 100 timeline items. After an upgrade from one of them, the first sync reads every open pull request once more, for about one point each. Merged and closed ones stay as they were stored.

### Trends and history

A trend compares a window with the one just before it, so it needs twice the window: 14 days of history for 7 days, 60 for 30 and 180 for 90. It is shown only when teampulse has read that whole time from GitHub for every scope it syncs. Otherwise the page says **not enough history to compare**. A team that was simply inactive still gets its trends.

- With the default `sync.history_days` of 90, the 90-day view has no trend until teampulse has run for 90 days. Nothing needs to be done: trends appear on their own. **Today** always covers 30 days, so it has its trends right after the first sync.
- Trends wait for a sync that is catching up, such as an unfinished first one. A sync that fails for less time than the window does not hide them.
- Raising `sync.history_days` later does not read older data, so it does not bring trends sooner.
- When teampulse is stopped for longer than `sync.history_days`, the time in between is never read, and history starts again after it.
- With `scope: viewer`, a newly discovered scope hides trends until it is read, then those its history does not cover. A scope the token no longer reaches stops counting at the next sync. After a restart, the scopes of the latest sync count until the new one has listed them.
- Versions that did not record where history starts can't prove any. After an upgrade from one of them, trends come back 14 days later for the 7-day window, 60 for 30 days and 180 for 90 days, counted from the last sync before the upgrade.

### Limits

- Only pull request activity counts. Commits pushed straight to a branch without a pull request, issue work and anything outside GitHub are invisible, so a quiet person may simply be busy elsewhere. Use the check-in list as a prompt to talk, not as a verdict.
- Each pull request reads 50 comments per review and 20 requested reviewers.
- When the whole timeline of a pull request can't be read, the one stored before stays, or the pull request is missing if it was never stored. Every sync tries again, after the others that are waiting, and logs a warning. This goes on for a pull request GitHub no longer returns.
- GitHub records a reply in a review thread as a review, so heavy thread discussions raise the review count.
- GitHub dates commits, not pushes. After a push that leaves only commits older than the last review, a blocker is counted from that review.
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

Prebuilt binaries for Linux (amd64 and arm64), macOS (arm64) and Windows (amd64) are on the [Releases page](https://github.com/Luckystrike561/teampulse/releases), with their checksums in `SHA256SUMS`. On Linux and macOS, make the downloaded file executable with `chmod +x`. `teampulse -version` prints the version of a binary, or `teampulse dev` for one built without a version.

## Configuration

Settings come from an optional YAML file (`-config teampulse.yaml`, see [teampulse.example.yaml](teampulse.example.yaml)) and `TEAMPULSE_*` environment variables, which win. Nested keys join with `_`: `team.quiet_working_days` is `TEAMPULSE_TEAM_QUIET_WORKING_DAYS`.

| Key | Default | Meaning |
|---|---|---|
| `github.token` / `github.token_file` | required | Token, or a file holding it |
| `github.scope` | required | Search qualifiers selecting pull requests, such as `org:acme` or `repo:acme/api repo:acme/web`, kept as one search. `viewer` syncs every repository the token's user owns, collaborates on or reaches through an organization |
| `github.endpoint` | `https://api.github.com/graphql` | GraphQL endpoint, for GitHub Enterprise Server |
| `github.rate_limit_reserve_percent` | `50` | Share of the account's GraphQL rate limit teampulse never uses, left to your other tools. 0 to 90 |
| `team.members` | everyone active in scope | Logins tracked (space separated in the environment). Bots are always left out |
| `team.quiet_working_days` | `3` | Working days without activity before someone is listed for a check-in |
| `team.stuck_after` | `24h` | How long a pull request waits on the same thing before it is listed as stuck |
| `team.time_zone` | `UTC` | IANA time zone working hours are judged in, such as `Europe/Paris` |
| `sync.interval` | `15m` | Time between syncs |
| `sync.history_days` | `90` | How far back the first sync reads. [Trends](#trends-and-history) need twice the window shown |
| `server.listen_address` | `:8080` | Address to listen on |
| `server.webhook_secret` / `server.webhook_secret_file` | disabled | Enables `POST /webhook` with this secret |
| `server.mcp_token` / `server.mcp_token_file` | none | Bearer token `/mcp` requires. Without it `/mcp` is as open as the pages |
| `database.path` | `teampulse.db` | SQLite database file |

### Webhook

Add an organization (or repository) webhook pointing at `https://<host>/webhook`, content type `application/json`, with the secret from `server.webhook_secret`, and select the events *Pull requests*, *Pull request reviews*, *Pull request review comments*, *Issue comments* and *Check suites*. Deliveries with a wrong signature are refused with `401`.

### MCP

`/mcp` is a streamable HTTP MCP endpoint (stateless, so it works behind a load balancer or gateway). Point any MCP client at `https://<host>/mcp`, with the header `Authorization: Bearer <token>` when `server.mcp_token` is set. Browser cross-origin requests are refused.

| Tool | Answers |
|---|---|
| `get_overview` | Open, awaiting review, merged and closed unmerged pull requests, reviews, active contributors, repositories, median cycle time and first review wait, and the open pull requests by blocker and by age |
| `get_activity` | For everyone or one `login`: pull requests opened, merged and closed, reviews, actions and median cycle time per day (per week past 31 days), and actions by weekday and hour |
| `list_check_ins` | People quiet for `team.quiet_working_days`, with their open pull requests and blockers |
| `list_stuck_pull_requests` | Open pull requests waiting longer than `team.stuck_after`, why, and on whom |
| `list_contributors` | Every contributor ranked on one metric, with the medians and, with enough history, each person's counts over the window before |
| `get_person` | One person's stats against the medians and, with enough history, the window before, their pull requests' phases, reviews waiting on them, who reviews them and whom they review, off-hours share |
| `list_review_pairs` | Reviews each person gave on each author's pull requests |
| `list_repositories` | Each repository's open, merged and stuck pull requests, contributors and bus factor |
| `get_sync_status` | Whether a sync is running and how the latest one ended |
| `start_sync` | Starts a sync, like **Sync now** |

The read tools take an optional `repo` (`owner/name`) and `window_days` (1 to 365, default 30), except `list_stuck_pull_requests`, which only takes `repo`, and `list_repositories`, which only takes `window_days`. Durations are returned in hours.

`list_contributors` and `get_person` return `has_enough_history`. When it is `false`, `previous` is absent: the window before is [not stored whole](#trends-and-history), which is not the same as no change.

For a local client such as Claude Code:

```sh
claude mcp add --transport http teampulse http://localhost:8080/mcp --header "Authorization: Bearer $TOKEN"
```

### Health and metrics

Two URLs for monitoring tools, as open as the pages. They never return a name, a repository or the detail of an error, which is in the logs instead.

| URL | Answers |
|---|---|
| `GET /healthz` | `200` when the database can be read, `503` when it can't. It does not depend on GitHub or on the sync, so restarting teampulse on a `503` never turns a GitHub outage into a restart loop |
| `GET /metrics` | `teampulse_last_successful_sync_timestamp_seconds`, in the Prometheus text format: when the last sync that completed for every scope finished, as a Unix timestamp. `503` without any metric when the database can't be read |

- A failed or paused sync does not change the value, and a restart keeps it. Its age is `time() - teampulse_last_successful_sync_timestamp_seconds`.
- The metric has no value until a sync succeeds, on a new database and after an upgrade from a version that did not record it. An alert on the age alone stays silent then, so combine it with `absent()`.
- A pull request that [can't be read](#limits) does not fail the sync, so it does not hold the value back.
- Each request opens the database file again, and gives up after 2 seconds.

## Development

```sh
just generate   # templ, sqlc and mocks
just test       # go test -race ./...
just e2e        # go test -race -count=1 -run '^TestEndToEnd' ./cmd/teampulse
just lint       # golangci-lint
just run        # uses `gh auth token` when TEAMPULSE_GITHUB_TOKEN is unset
```

The end-to-end tests start the real server on a temporary SQLite database, point it at a fake GitHub API and use it over HTTP: pages, **Sync now**, webhook and MCP. They need no secret, and no network once the Go modules are downloaded. `just test` and CI run them with the other tests.

templ, sqlc and mockgen are Go tool dependencies (`go tool templ`), so no separate install is needed. Generated code (`*_templ.go`, `internal/store/db`, `*_mock.go`) is committed and CI checks it is current.

The container image and the GitHub releases are published only after the tests, the lint and the generated code check pass on the same commit.

To change the database schema, add the next numbered file to `internal/store/migrations`, such as `0004_add_labels.up.sql`. At each start, teampulse applies the migrations the database does not have yet, in order and each in its own transaction, and records the number of the last one in SQLite's `user_version`. A migration that fails is undone and stops the start with an error naming it. Foreign keys stay on while a migration runs, so dropping `pull_requests` would also delete the events and reviewers that reference it. Never edit a released migration: databases that already have it will not run it again.

| Path | Role |
|---|---|
| `cmd/teampulse` | Wiring only, and the end-to-end tests |
| `internal/config` | Viper config, defaults and validation |
| `internal/github` | GraphQL client and mapping to the model |
| `internal/collector` | Incremental sync and webhook refreshes |
| `internal/store` | SQLite through sqlc (`queries/`, `migrations/`) |
| `internal/insight` | Phases, blockers, stats, ranking, check-ins |
| `internal/web` | Handlers, templ pages, vendored htmx |
| `internal/mcpserver` | MCP tools over streamable HTTP, bearer token check |
| `internal/webhook` | Signature check and event routing |
| `internal/health` | `/healthz` and `/metrics` |
