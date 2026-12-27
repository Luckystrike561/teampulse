package insight

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// Median is the middle value of a sample, unknown when the sample is empty.
type Median struct {
	Value   time.Duration
	IsKnown bool
}

func medianOf(values []time.Duration) Median {
	if len(values) == 0 {
		return Median{}
	}

	sorted := slices.Clone(values)
	slices.Sort(sorted)

	return Median{Value: sorted[len(sorted)/2], IsKnown: true}
}

func medianInt(values []int) int {
	if len(values) == 0 {
		return 0
	}

	sorted := slices.Clone(values)
	slices.Sort(sorted)

	return sorted[len(sorted)/2]
}

// percentileOf is the nearest-rank percentile of a sample, unknown when the
// sample is empty.
func percentileOf(values []time.Duration, percent int) Median {
	if len(values) == 0 {
		return Median{}
	}

	sorted := slices.Clone(values)
	slices.Sort(sorted)

	rank := max((len(sorted)*percent+99)/100, 1)

	return Median{Value: sorted[rank-1], IsKnown: true}
}

func percentOf(part, whole int) int {
	if whole == 0 {
		return 0
	}

	return part * 100 / whole
}

// LargePullRequestLines is the size above which a pull request counts as
// large: past it, reviews get slower and shallower.
const LargePullRequestLines = 400

// PersonStats is what one person did in a time window, and what they
// have open now.
type PersonStats struct {
	LastActivity time.Time
	Login        string

	// MedianCycle runs from creation to merge over their pull requests
	// merged in the window. P90Cycle is the cycle nine in ten of them beat.
	MedianCycle Median
	P90Cycle    Median
	// MedianReviewResponse runs from a review request to their review.
	MedianReviewResponse Median
	// MedianFirstReviewWait runs from their merged pull requests asking for
	// review to the first review by someone else: how long others made
	// them wait.
	MedianFirstReviewWait Median
	// MedianAuthorResponse is the time they took answering change requests,
	// over their merged pull requests that had some.
	MedianAuthorResponse Median
	// PendingReviewWait sums how long the open pull requests waiting on
	// their review have waited so far.
	PendingReviewWait time.Duration

	Opened int
	Merged int
	// MergedWithoutChangesPercent is the share of their merged pull requests
	// no review asked to change.
	MergedWithoutChangesPercent int
	// Abandoned counts their pull requests closed without merge in the window.
	Abandoned  int
	MedianSize int
	// LargePercent is the share of the pull requests they opened above
	// LargePullRequestLines.
	LargePercent int
	DraftPercent int
	ReviewRounds int
	Reviews      int
	// Approvals and ChangesRequested split their reviews on others' pull
	// requests by verdict. SilentApprovals are approvals on a pull request
	// they left no line or conversation comment on. A review's summary text
	// is not collected, so a written approval still counts as silent.
	Approvals        int
	SilentApprovals  int
	ChangesRequested int
	// ReviewsReceived counts reviews by other people on their pull requests.
	ReviewsReceived int
	ReviewComments  int
	Comments        int
	Commits         int
	ActiveDays      int
	// Repos counts the repositories they were active in.
	Repos          int
	OpenPRs        int
	PendingReviews int
}

// IsBot reports whether login is a GitHub App or bot account.
func IsBot(login string) bool {
	return strings.HasSuffix(login, "[bot]")
}

// ListPersonStats computes the stats of members over [since, now]. Without
// members, everyone who opened, reviewed or pushed is counted, bots aside.
func ListPersonStats(prs []*model.PullRequest, members []string, since, now time.Time) []PersonStats {
	if len(members) == 0 {
		members = participants(prs)
	}

	stats := make([]PersonStats, 0, len(members))
	for _, login := range members {
		stats = append(stats, personStats(prs, login, since, now))
	}

	return stats
}

func participants(prs []*model.PullRequest) []string {
	seen := map[string]bool{}
	for _, pr := range prs {
		seen[pr.Author] = true
		for _, event := range pr.Events {
			seen[event.Actor] = true
		}
	}

	logins := make([]string, 0, len(seen))
	for login := range seen {
		if login != "" && !IsBot(login) {
			logins = append(logins, login)
		}
	}

	slices.Sort(logins)

	return logins
}

func isWithin(at, since, now time.Time) bool {
	return !at.Before(since) && !at.After(now)
}

type activity struct {
	days             map[string]bool
	repos            map[string]bool
	lastActivity     time.Time
	cycles           []time.Duration
	firstReviewWaits []time.Duration
	authorResponses  []time.Duration
	responses        []time.Duration
	sizes            []int
	drafts           int
	large            int
	mergedClean      int
}

func (a *activity) record(repo string, at time.Time) {
	a.days[at.UTC().Format(time.DateOnly)] = true

	a.repos[repo] = true
	if at.After(a.lastActivity) {
		a.lastActivity = at
	}
}

func personStats(prs []*model.PullRequest, login string, since, now time.Time) PersonStats {
	stats := PersonStats{Login: login}

	seen := activity{days: map[string]bool{}, repos: map[string]bool{}}

	for _, pr := range prs {
		if pr.Author == login {
			countOwnPullRequest(&stats, &seen, pr, since, now)
		}

		countContributions(&stats, &seen, pr, login, since, now)
		countPendingReview(&stats, pr, login, now)
	}

	summarize(&stats, &seen)

	return stats
}

func summarize(stats *PersonStats, seen *activity) {
	stats.MedianCycle = medianOf(seen.cycles)
	stats.P90Cycle = percentileOf(seen.cycles, 90)
	stats.MedianSize = medianInt(seen.sizes)
	stats.MedianReviewResponse = medianOf(seen.responses)
	stats.MedianFirstReviewWait = medianOf(seen.firstReviewWaits)
	stats.MedianAuthorResponse = medianOf(seen.authorResponses)
	stats.ActiveDays = len(seen.days)
	stats.Repos = len(seen.repos)
	stats.LastActivity = seen.lastActivity
	stats.DraftPercent = percentOf(seen.drafts, stats.Opened)
	stats.LargePercent = percentOf(seen.large, stats.Opened)
	stats.MergedWithoutChangesPercent = percentOf(seen.mergedClean, stats.Merged)
}

func countOwnPullRequest(stats *PersonStats, seen *activity, pr *model.PullRequest, since, now time.Time) {
	if pr.IsOpen() {
		stats.OpenPRs++
	}

	if isWithin(pr.CreatedAt, since, now) {
		stats.Opened++

		seen.record(pr.Repo, pr.CreatedAt)

		seen.sizes = append(seen.sizes, pr.Size())
		if !pr.ReadyAt.Equal(pr.CreatedAt) {
			seen.drafts++
		}

		if pr.Size() > LargePullRequestLines {
			seen.large++
		}
	}

	if pr.State == model.PullRequestStateClosed && isWithin(pr.ClosedAt, since, now) {
		stats.Abandoned++
	}

	if !pr.MergedAt.IsZero() && isWithin(pr.MergedAt, since, now) {
		countMerged(stats, seen, pr, now)
	}

	for _, event := range pr.Events {
		if isReviewBy(event, pr.Author) && !IsBot(event.Actor) && isWithin(event.At, since, now) {
			stats.ReviewsReceived++
		}
	}
}

func countMerged(stats *PersonStats, seen *activity, pr *model.PullRequest, now time.Time) {
	stats.Merged++
	phases := PhasesOf(pr, now)
	seen.cycles = append(seen.cycles, phases.Cycle)
	stats.ReviewRounds += phases.ReviewRounds

	if phases.HasFirstReview {
		seen.firstReviewWaits = append(seen.firstReviewWaits, phases.FirstReviewWait)
	}

	if phases.ReviewRounds == 0 {
		seen.mergedClean++

		return
	}

	seen.authorResponses = append(seen.authorResponses, phases.AuthorResponse)
}

func countPendingReview(stats *PersonStats, pr *model.PullRequest, login string, now time.Time) {
	if !pr.IsOpen() || !slices.Contains(pr.PendingReviewers, login) {
		return
	}

	stats.PendingReviews++
	stats.PendingReviewWait += now.Sub(LastReviewRequest(pr, login))
}

func countContributions(
	stats *PersonStats, seen *activity, pr *model.PullRequest, login string, since, now time.Time,
) {
	var requestedAt time.Time

	for _, event := range pr.Events {
		if event.Kind == model.EventKindReviewRequested && event.Subject == login {
			requestedAt = event.At
		}

		if event.Actor != login || !isWithin(event.At, since, now) {
			continue
		}

		seen.record(pr.Repo, event.At)

		switch event.Kind {
		case model.EventKindReviewed:
			stats.Reviews++
			countVerdict(stats, pr, login, event.Subject)

			if !requestedAt.IsZero() {
				seen.responses = append(seen.responses, event.At.Sub(requestedAt))
				requestedAt = time.Time{}
			}
		case model.EventKindReviewComment:
			stats.ReviewComments++
		case model.EventKindComment:
			stats.Comments++
		case model.EventKindCommit:
			stats.Commits++
		case model.EventKindUnspecified, model.EventKindReadyForReview,
			model.EventKindReviewRequested, model.EventKindMerged:
		}
	}
}

func countVerdict(stats *PersonStats, pr *model.PullRequest, login, verdict string) {
	if pr.Author == login {
		return
	}

	switch verdict {
	case model.ReviewVerdictApproved:
		stats.Approvals++

		if !hasCommented(pr, login) {
			stats.SilentApprovals++
		}
	case model.ReviewVerdictChangesRequested:
		stats.ChangesRequested++
	}
}

func hasCommented(pr *model.PullRequest, login string) bool {
	return slices.ContainsFunc(pr.Events, func(e model.Event) bool {
		return e.Actor == login && (e.Kind == model.EventKindReviewComment || e.Kind == model.EventKindComment)
	})
}

// Column is a sortable column of the contributor ranking.
type Column int

// Columns the contributor ranking sorts by.
const (
	ColumnUnspecified Column = iota
	ColumnMerged
	ColumnCycle
	ColumnSize
	ColumnReviews
	ColumnReviewResponse
	ColumnReviewComments
	ColumnCommits
	ColumnActiveDays
	ColumnLastActivity
	ColumnAuthorResponse
	ColumnMergedWithoutChanges
)

// Columns lists the sortable columns in display order.
var Columns = []Column{
	ColumnMerged, ColumnMergedWithoutChanges, ColumnCycle, ColumnSize, ColumnAuthorResponse,
	ColumnReviews, ColumnReviewResponse, ColumnReviewComments, ColumnCommits, ColumnActiveDays,
	ColumnLastActivity,
}

// Key is the column's name in URLs.
func (c Column) Key() string {
	switch c {
	case ColumnMerged:
		return "merged"
	case ColumnCycle:
		return "cycle"
	case ColumnSize:
		return "size"
	case ColumnReviews:
		return "reviews"
	case ColumnReviewResponse:
		return "review_response"
	case ColumnReviewComments:
		return "review_comments"
	case ColumnCommits:
		return "commits"
	case ColumnActiveDays:
		return "active_days"
	case ColumnLastActivity:
		return "last_activity"
	case ColumnAuthorResponse:
		return "author_response"
	case ColumnMergedWithoutChanges:
		return "merged_without_changes"
	case ColumnUnspecified:
		return ""
	default:
		return ""
	}
}

// ParseColumn is the inverse of Column.Key.
func ParseColumn(key string) Column {
	for _, column := range Columns {
		if column.Key() == key {
			return column
		}
	}

	return ColumnUnspecified
}

// IsLowerBetter reports whether a smaller value ranks first, as with
// durations and pull request size.
func (c Column) IsLowerBetter() bool {
	return c == ColumnCycle || c == ColumnSize || c == ColumnReviewResponse || c == ColumnAuthorResponse
}

// SortPersonStats orders stats best first on column, an unknown median
// last, ties by login. Without a column they are ordered by login.
func SortPersonStats(stats []PersonStats, column Column) {
	slices.SortStableFunc(stats, func(a, b PersonStats) int {
		if order := compareOn(a, b, column); order != 0 {
			return order
		}

		return cmp.Compare(a.Login, b.Login)
	})
}

func compareOn(a, b PersonStats, column Column) int {
	switch column {
	case ColumnMerged:
		return cmp.Compare(b.Merged, a.Merged)
	case ColumnCycle:
		return compareMedians(a.MedianCycle, b.MedianCycle)
	case ColumnSize:
		return cmp.Compare(a.MedianSize, b.MedianSize)
	case ColumnReviews:
		return cmp.Compare(b.Reviews, a.Reviews)
	case ColumnReviewResponse:
		return compareMedians(a.MedianReviewResponse, b.MedianReviewResponse)
	case ColumnReviewComments:
		return cmp.Compare(b.ReviewComments, a.ReviewComments)
	case ColumnCommits:
		return cmp.Compare(b.Commits, a.Commits)
	case ColumnActiveDays:
		return cmp.Compare(b.ActiveDays, a.ActiveDays)
	case ColumnLastActivity:
		return b.LastActivity.Compare(a.LastActivity)
	case ColumnAuthorResponse:
		return compareMedians(a.MedianAuthorResponse, b.MedianAuthorResponse)
	case ColumnMergedWithoutChanges:
		return compareMergedWithoutChanges(a, b)
	case ColumnUnspecified:
		return 0
	default:
		return 0
	}
}

// compareMergedWithoutChanges ranks people who merged nothing last, since
// their 0% means no data rather than every merge needing changes.
func compareMergedWithoutChanges(a, b PersonStats) int {
	if hasA, hasB := a.Merged > 0, b.Merged > 0; hasA != hasB {
		if hasA {
			return -1
		}

		return 1
	}

	return cmp.Compare(b.MergedWithoutChangesPercent, a.MergedWithoutChangesPercent)
}

func compareMedians(a, b Median) int {
	switch {
	case a.IsKnown != b.IsKnown && a.IsKnown:
		return -1
	case a.IsKnown != b.IsKnown:
		return 1
	default:
		return cmp.Compare(a.Value, b.Value)
	}
}

// Medians is the middle value of each habit across the contributors who
// have one, for comparing a person with everyone else.
type Medians struct {
	Cycle                       Median
	P90Cycle                    Median
	ReviewResponse              Median
	FirstReviewWait             Median
	AuthorResponse              Median
	Size                        int
	LargePercent                int
	DraftPercent                int
	MergedWithoutChangesPercent int
	Reviews                     int
	ReviewsReceived             int
	ActiveDays                  int
}

func appendKnown(values []time.Duration, median Median) []time.Duration {
	if !median.IsKnown {
		return values
	}

	return append(values, median.Value)
}

// MediansOf computes the medians over stats.
func MediansOf(stats []PersonStats) Medians {
	var (
		cycles, p90Cycles, responses, firstReviewWaits, authorResponses []time.Duration
		sizes, large, drafts, mergedWithoutChanges                      []int
	)

	reviews := make([]int, 0, len(stats))
	received := make([]int, 0, len(stats))
	days := make([]int, 0, len(stats))

	for _, person := range stats {
		cycles = appendKnown(cycles, person.MedianCycle)
		p90Cycles = appendKnown(p90Cycles, person.P90Cycle)
		responses = appendKnown(responses, person.MedianReviewResponse)
		firstReviewWaits = appendKnown(firstReviewWaits, person.MedianFirstReviewWait)
		authorResponses = appendKnown(authorResponses, person.MedianAuthorResponse)

		if person.Opened > 0 {
			sizes = append(sizes, person.MedianSize)
			large = append(large, person.LargePercent)
			drafts = append(drafts, person.DraftPercent)
		}

		if person.Merged > 0 {
			mergedWithoutChanges = append(mergedWithoutChanges, person.MergedWithoutChangesPercent)
		}

		reviews = append(reviews, person.Reviews)
		received = append(received, person.ReviewsReceived)
		days = append(days, person.ActiveDays)
	}

	return Medians{
		Cycle:                       medianOf(cycles),
		P90Cycle:                    medianOf(p90Cycles),
		ReviewResponse:              medianOf(responses),
		FirstReviewWait:             medianOf(firstReviewWaits),
		AuthorResponse:              medianOf(authorResponses),
		Size:                        medianInt(sizes),
		LargePercent:                medianInt(large),
		DraftPercent:                medianInt(drafts),
		MergedWithoutChangesPercent: medianInt(mergedWithoutChanges),
		Reviews:                     medianInt(reviews),
		ReviewsReceived:             medianInt(received),
		ActiveDays:                  medianInt(days),
	}
}

// WorkingDaysBetween counts the weekdays after from up to and including to.
func WorkingDaysBetween(from, to time.Time) int {
	days := 0

	for day := startOfDay(from).AddDate(0, 0, 1); !day.After(to); day = day.AddDate(0, 0, 1) {
		if weekday := day.Weekday(); weekday != time.Saturday && weekday != time.Sunday {
			days++
		}
	}

	return days
}

func startOfDay(t time.Time) time.Time {
	year, month, day := t.Date()

	return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
}

// CheckIn is a person quiet for long enough to call, with what may be
// holding them.
type CheckIn struct {
	LastActivity time.Time
	Login        string
	// Blocked are their open pull requests and what each waits for.
	Blocked          []StuckPullRequest
	QuietWorkingDays int
	PendingReviews   int
}

// ListCheckIns lists the people with no activity for at least
// quietWorkingDays working days, quietest first. Someone never seen counts
// as quiet for the whole window.
func ListCheckIns(stats []PersonStats, prs []*model.PullRequest, since, now time.Time, quietWorkingDays int) []CheckIn {
	var checkIns []CheckIn

	for _, person := range stats {
		lastSeen := person.LastActivity
		if lastSeen.IsZero() {
			lastSeen = since
		}

		quiet := WorkingDaysBetween(lastSeen, now)
		if quiet < quietWorkingDays {
			continue
		}

		checkIns = append(checkIns, CheckIn{
			Login:            person.Login,
			LastActivity:     person.LastActivity,
			QuietWorkingDays: quiet,
			PendingReviews:   person.PendingReviews,
			Blocked:          blockedPullRequestsOf(prs, person.Login, now),
		})
	}

	slices.SortStableFunc(checkIns, func(a, b CheckIn) int {
		return cmp.Compare(b.QuietWorkingDays, a.QuietWorkingDays)
	})

	return checkIns
}

func blockedPullRequestsOf(prs []*model.PullRequest, login string, now time.Time) []StuckPullRequest {
	var blocked []StuckPullRequest

	for _, pr := range prs {
		if pr.IsOpen() && pr.Author == login {
			blocker := BlockerOf(pr)
			blocked = append(blocked, StuckPullRequest{PullRequest: pr, Blocker: blocker, Age: now.Sub(blocker.Since)})
		}
	}

	return blocked
}
