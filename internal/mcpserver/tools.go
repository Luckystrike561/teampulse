package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Luckystrike561/teampulse/internal/insight"
	"github.com/Luckystrike561/teampulse/internal/model"
)

const (
	defaultWindowDays = 30
	maxWindowDays     = 365
	defaultColumn     = insight.ColumnMerged
)

var errLoadPullRequests = errors.New("couldn't load pull requests")

type repoInput struct {
	Repo string `json:"repo,omitempty" jsonschema:"owner/name, every repository when empty"`
}

type windowInput struct {
	WindowDays int `json:"window_days,omitempty" jsonschema:"days back to look, 1 to 365, default 30"`
}

type scopeInput struct {
	Repo       string `json:"repo,omitempty" jsonschema:"owner/name, every repository when empty"`
	WindowDays int    `json:"window_days,omitempty" jsonschema:"days back to look, 1 to 365, default 30"`
}

type contributorsInput struct {
	Repo       string `json:"repo,omitempty" jsonschema:"owner/name, every repository when empty"`
	Sort       string `json:"sort,omitempty" jsonschema:"metric to rank by, best first, default merged"`
	WindowDays int    `json:"window_days,omitempty" jsonschema:"days back to look, 1 to 365, default 30"`
}

type personInput struct {
	Login      string `json:"login" jsonschema:"GitHub login of the person"`
	Repo       string `json:"repo,omitempty" jsonschema:"owner/name, every repository when empty"`
	WindowDays int    `json:"window_days,omitempty" jsonschema:"days back to look, 1 to 365, default 30"`
}

type overviewOutput struct {
	Window             windowOutput `json:"window"`
	OpenPullRequests   int          `json:"open_pull_requests"`
	AwaitingReview     int          `json:"awaiting_review" jsonschema:"open pull requests waiting on requested reviewers"`
	MergedPullRequests int          `json:"merged_pull_requests"`
	ActiveContributors int          `json:"active_contributors" jsonschema:"people active at least one day"`
	Repositories       int          `json:"repositories" jsonschema:"repositories with activity in the window"`
}

type checkInsOutput struct {
	Window           windowOutput    `json:"window"`
	CheckIns         []checkInOutput `json:"check_ins" jsonschema:"quietest first"`
	QuietWorkingDays int             `json:"quiet_working_days_threshold" jsonschema:"quiet days before listing"`
}

type stuckOutput struct {
	Repo            string                     `json:"repo,omitempty"`
	PullRequests    []blockedPullRequestOutput `json:"pull_requests" jsonschema:"longest waiting first"`
	StuckAfterHours float64                    `json:"stuck_after_hours" jsonschema:"wait before listing as stuck"`
}

type contributorsOutput struct {
	Window       windowOutput                   `json:"window"`
	Sort         string                         `json:"sort"`
	Contributors []personStatsOutput            `json:"contributors"`
	Previous     map[string]previousStatsOutput `json:"previous" jsonschema:"by login, the window before"`
	Medians      mediansOutput                  `json:"medians" jsonschema:"median of each habit across contributors"`
}

type personOutput struct {
	Window              windowOutput                `json:"window"`
	Stats               personStatsOutput           `json:"stats"`
	Previous            previousStatsOutput         `json:"previous" jsonschema:"the window before, for trends"`
	TeamMedians         mediansOutput               `json:"team_medians"`
	TimeZone            string                      `json:"time_zone"`
	Authored            []authoredPullRequestOutput `json:"authored" jsonschema:"open, or updated in the window"`
	AwaitingTheirReview []blockedPullRequestOutput  `json:"awaiting_their_review" jsonschema:"longest waiting first"`
	ReviewedBy          []reviewCountOutput         `json:"reviewed_by" jsonschema:"who reviewed their PRs"`
	ReviewsFor          []reviewCountOutput         `json:"reviews_for" jsonschema:"whose PRs they reviewed"`
	QuietWorkingDays    int                         `json:"quiet_working_days" jsonschema:"since last activity"`
	OffHoursPercent     int                         `json:"off_hours_percent" jsonschema:"weekend or outside 8 to 20"`
}

type reviewPairsOutput struct {
	Window windowOutput       `json:"window"`
	Pairs  []reviewPairOutput `json:"pairs" jsonschema:"most reviews first"`
}

type repositoriesOutput struct {
	Window       windowOutput      `json:"window"`
	Repositories []repoStatsOutput `json:"repositories" jsonschema:"most recently active first"`
}

func (s *Server) addTools(server *mcp.Server) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_overview",
		Description: "Counts open, awaiting review and merged pull requests, active contributors and repositories.",
		Annotations: readOnly,
	}, s.getOverview)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_check_ins",
		Description: "Lists the people with no pull request, review, comment or commit for the configured number " +
			"of working days, quietest first, with their open pull requests and what each waits for.",
		Annotations: readOnly,
	}, s.listCheckIns)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_stuck_pull_requests",
		Description: "Lists open pull requests waiting on the same thing for longer than the configured threshold, " +
			"with the reason (no reviewer, waiting for review, CI failing, changes requested, approved not merged) " +
			"and who can unblock them. Drafts are left out.",
		Annotations: readOnly,
	}, s.listStuckPullRequests)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_contributors",
		Description: "Ranks every contributor on one metric over the window, with the median of each habit " +
			"across contributors. Sort keys: " + columnKeys() + ".",
		Annotations: readOnly,
	}, s.listContributors)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_person",
		Description: "Shows one person's stats against the team medians and the window before, the phases of " +
			"the pull requests they authored, the pull requests waiting on their review, who reviews them, " +
			"whom they review and how much of their activity falls on weekends or outside working hours.",
		Annotations: readOnly,
	}, s.getPerson)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_review_pairs",
		Description: "Counts the reviews each person gave on each author's pull requests, most first. " +
			"Shows who carries the review load, knowledge silos and people only one colleague reviews.",
		Annotations: readOnly,
	}, s.listReviewPairs)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_repositories",
		Description: "Lists each repository with its open, merged and stuck pull requests and its contributors.",
		Annotations: readOnly,
	}, s.listRepositories)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_sync_status",
		Description: "Reports whether a GitHub sync is running and how the latest one ended.",
		Annotations: readOnly,
	}, s.getSyncStatus)
	mcp.AddTool(server, &mcp.Tool{
		Name: "start_sync",
		Description: "Starts a GitHub sync unless one is running, and returns at once. " +
			"Call get_sync_status to see when it ends.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, s.startSync)
}

// snapshot is the stored pull requests over a window, narrowed to a
// repository when one was asked for. Previous reaches back one more
// window, for trends.
type snapshot struct {
	PullRequests []*model.PullRequest
	Previous     []*model.PullRequest
	Repos        []string
	Window       windowOutput
	Since        time.Time
	Now          time.Time
}

func (s *Server) loadSnapshot(ctx context.Context, repo string, windowDays int) (snapshot, error) {
	if windowDays == 0 {
		windowDays = defaultWindowDays
	}

	if windowDays < 1 || windowDays > maxWindowDays {
		return snapshot{}, fmt.Errorf("couldn't use window_days %d: want 1 to %d", windowDays, maxWindowDays)
	}

	now := s.now()
	since := now.AddDate(0, 0, -windowDays)

	all, err := s.prs.ListPullRequests(ctx, insight.PreviousSince(since, now))
	if err != nil {
		slog.ErrorContext(ctx, "couldn't list pull requests", "error", err)

		return snapshot{}, errLoadPullRequests
	}

	prs := insight.ListUpdatedSince(all, since)

	repos := insight.ListRepos(prs)
	if repo != "" {
		if !slices.Contains(repos, repo) {
			return snapshot{}, fmt.Errorf(
				"couldn't find pull requests in %q over the last %d days, repositories with activity: %s",
				repo, windowDays, strings.Join(repos, ", "))
		}

		isElsewhere := func(pr *model.PullRequest) bool { return pr.Repo != repo }
		prs = slices.DeleteFunc(prs, isElsewhere)
		all = slices.DeleteFunc(all, isElsewhere)
	}

	return snapshot{
		PullRequests: prs,
		Previous:     all,
		Repos:        repos,
		Window:       windowOutput{Since: since, Until: now, Repo: repo, Days: windowDays},
		Since:        since,
		Now:          now,
	}, nil
}

func (s *Server) personStats(snap snapshot) []insight.PersonStats {
	return insight.ListPersonStats(snap.PullRequests, s.settings.Members, snap.Since, snap.Now)
}

func (s *Server) getOverview(
	ctx context.Context, _ *mcp.CallToolRequest, input scopeInput,
) (*mcp.CallToolResult, overviewOutput, error) {
	snap, err := s.loadSnapshot(ctx, input.Repo, input.WindowDays)
	if err != nil {
		return nil, overviewOutput{}, err
	}

	overview := insight.OverviewOf(snap.PullRequests, s.personStats(snap), snap.Since, snap.Now)

	return nil, overviewOutput{
		Window:             snap.Window,
		OpenPullRequests:   overview.Open,
		AwaitingReview:     overview.AwaitingReview,
		MergedPullRequests: overview.Merged,
		ActiveContributors: overview.Contributors,
		Repositories:       len(snap.Repos),
	}, nil
}

func (s *Server) listCheckIns(
	ctx context.Context, _ *mcp.CallToolRequest, input scopeInput,
) (*mcp.CallToolResult, checkInsOutput, error) {
	snap, err := s.loadSnapshot(ctx, input.Repo, input.WindowDays)
	if err != nil {
		return nil, checkInsOutput{}, err
	}

	checkIns := insight.ListCheckIns(s.personStats(snap), snap.PullRequests, snap.Since, snap.Now,
		s.settings.QuietWorkingDays)

	return nil, checkInsOutput{
		Window:           snap.Window,
		CheckIns:         checkInsToOutput(checkIns, snap.Now),
		QuietWorkingDays: s.settings.QuietWorkingDays,
	}, nil
}

func (s *Server) listStuckPullRequests(
	ctx context.Context, _ *mcp.CallToolRequest, input repoInput,
) (*mcp.CallToolResult, stuckOutput, error) {
	snap, err := s.loadSnapshot(ctx, input.Repo, defaultWindowDays)
	if err != nil {
		return nil, stuckOutput{}, err
	}

	stuck := insight.ListStuck(snap.PullRequests, snap.Now, s.settings.StuckAfter)

	return nil, stuckOutput{
		Repo:            input.Repo,
		PullRequests:    blockedPullRequestsToOutput(stuck, snap.Now),
		StuckAfterHours: hours(s.settings.StuckAfter),
	}, nil
}

func (s *Server) listContributors(
	ctx context.Context, _ *mcp.CallToolRequest, input contributorsInput,
) (*mcp.CallToolResult, contributorsOutput, error) {
	column := defaultColumn
	if input.Sort != "" {
		column = insight.ParseColumn(input.Sort)
	}

	if column == insight.ColumnUnspecified {
		return nil, contributorsOutput{}, fmt.Errorf("couldn't sort by %q: want one of %s", input.Sort, columnKeys())
	}

	snap, err := s.loadSnapshot(ctx, input.Repo, input.WindowDays)
	if err != nil {
		return nil, contributorsOutput{}, err
	}

	stats := s.personStats(snap)
	insight.SortPersonStats(stats, column)

	contributors := make([]personStatsOutput, 0, len(stats))
	for _, person := range stats {
		contributors = append(contributors, personStatsToOutput(person))
	}

	previous := map[string]previousStatsOutput{}
	for login, person := range insight.PreviousStatsByLogin(snap.Previous, stats, snap.Since, snap.Now) {
		previous[login] = previousStatsToOutput(person)
	}

	return nil, contributorsOutput{
		Window:       snap.Window,
		Sort:         column.Key(),
		Contributors: contributors,
		Previous:     previous,
		Medians:      mediansToOutput(insight.MediansOf(stats)),
	}, nil
}

func columnKeys() string {
	keys := make([]string, 0, len(insight.Columns))
	for _, column := range insight.Columns {
		keys = append(keys, column.Key())
	}

	return strings.Join(keys, ", ")
}

func (s *Server) getPerson(
	ctx context.Context, _ *mcp.CallToolRequest, input personInput,
) (*mcp.CallToolResult, personOutput, error) {
	login := strings.TrimSpace(input.Login)
	if login == "" {
		return nil, personOutput{}, errors.New("couldn't find a person: login is empty")
	}

	snap, err := s.loadSnapshot(ctx, input.Repo, input.WindowDays)
	if err != nil {
		return nil, personOutput{}, err
	}

	person := insight.ListPersonStats(snap.PullRequests, []string{login}, snap.Since, snap.Now)[0]
	previous := insight.PreviousStatsByLogin(snap.Previous, []insight.PersonStats{person}, snap.Since, snap.Now)
	pairs := insight.ListReviewPairs(snap.PullRequests, snap.Since, snap.Now)

	lastSeen := person.LastActivity
	if lastSeen.IsZero() {
		lastSeen = snap.Since
	}

	return nil, personOutput{
		Window:      snap.Window,
		Stats:       personStatsToOutput(person),
		Previous:    previousStatsToOutput(previous[login]),
		TeamMedians: mediansToOutput(insight.MediansOf(s.personStats(snap))),
		TimeZone:    s.settings.Location.String(),
		Authored: authoredToOutput(
			insight.ListAuthored(snap.PullRequests, login, snap.Since, snap.Now), snap.Now),
		AwaitingTheirReview: blockedPullRequestsToOutput(
			insight.ListAwaitingReview(snap.PullRequests, login, snap.Now), snap.Now),
		ReviewedBy:       reviewCountsToOutput(insight.ListReviewersOf(pairs, login)),
		ReviewsFor:       reviewCountsToOutput(insight.ListAuthorsReviewedBy(pairs, login)),
		QuietWorkingDays: insight.WorkingDaysBetween(lastSeen, snap.Now),
		OffHoursPercent: insight.OffHoursPercent(snap.PullRequests, login, snap.Since, snap.Now,
			s.settings.Location),
	}, nil
}

func (s *Server) listReviewPairs(
	ctx context.Context, _ *mcp.CallToolRequest, input scopeInput,
) (*mcp.CallToolResult, reviewPairsOutput, error) {
	snap, err := s.loadSnapshot(ctx, input.Repo, input.WindowDays)
	if err != nil {
		return nil, reviewPairsOutput{}, err
	}

	return nil, reviewPairsOutput{
		Window: snap.Window,
		Pairs:  reviewPairsToOutput(insight.ListReviewPairs(snap.PullRequests, snap.Since, snap.Now)),
	}, nil
}

func (s *Server) listRepositories(
	ctx context.Context, _ *mcp.CallToolRequest, input windowInput,
) (*mcp.CallToolResult, repositoriesOutput, error) {
	snap, err := s.loadSnapshot(ctx, "", input.WindowDays)
	if err != nil {
		return nil, repositoriesOutput{}, err
	}

	repos := insight.ListRepoStats(snap.PullRequests, snap.Since, snap.Now, s.settings.StuckAfter)

	return nil, repositoriesOutput{Window: snap.Window, Repositories: repoStatsToOutput(repos)}, nil
}

func (s *Server) getSyncStatus(
	context.Context, *mcp.CallToolRequest, struct{},
) (*mcp.CallToolResult, syncStatusOutput, error) {
	return nil, syncStatusToOutput(s.syncer.Status()), nil
}

func (s *Server) startSync(
	context.Context, *mcp.CallToolRequest, struct{},
) (*mcp.CallToolResult, syncStatusOutput, error) {
	s.syncer.Trigger()

	status := syncStatusToOutput(s.syncer.Status())
	status.IsRunning = true

	return nil, status, nil
}
