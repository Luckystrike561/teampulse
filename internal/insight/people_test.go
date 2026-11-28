package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestWorkingDaysBetween(t *testing.T) {
	t.Parallel()

	friday := time.Date(2026, time.October, 9, 17, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		from, to time.Time
		want     int
	}{
		{name: "Success same day", from: friday, to: friday.Add(time.Hour), want: 0},
		{name: "Success weekend is skipped", from: friday, to: friday.AddDate(0, 0, 3), want: 1},
		{name: "Success two weeks", from: monday, to: monday.AddDate(0, 0, 14), want: 10},
		{name: "Success to before from", from: friday, to: monday, want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, WorkingDaysBetween(c.from, c.to))
		})
	}
}

func reviewedPullRequest() *model.PullRequest {
	return &model.PullRequest{
		Author:    "ann",
		State:     model.PullRequestStateMerged,
		CreatedAt: monday,
		ReadyAt:   monday,
		MergedAt:  hoursAfter(monday, 10),
		Additions: 30,
		Deletions: 10,
		Events: []model.Event{
			event(0, model.EventKindCommit, "ann", ""),
			event(1, model.EventKindReviewRequested, "ann", "bob"),
			event(4, model.EventKindReviewComment, "bob", ""),
			event(4, model.EventKindReviewed, "bob", model.ReviewVerdictApproved),
			event(10, model.EventKindMerged, "ann", ""),
		},
	}
}

func TestListPersonStats(t *testing.T) {
	t.Parallel()

	prs := []*model.PullRequest{
		reviewedPullRequest(),
		{Author: "dependabot[bot]", State: model.PullRequestStateOpen, CreatedAt: monday, PendingReviewers: []string{"bob"}},
	}
	now := hoursAfter(monday, 48)

	stats := ListPersonStats(prs, nil, monday.AddDate(0, 0, -7), now)

	known := func(hours int) Median { return Median{Value: time.Duration(hours) * time.Hour, IsKnown: true} }
	assert.Equal(t, []PersonStats{
		{
			Login: "ann", LastActivity: hoursAfter(monday, 10),
			MedianCycle: known(10), P90Cycle: known(10), MedianFirstReviewWait: known(4),
			Opened: 1, Merged: 1, MergedWithoutChangesPercent: 100, MedianSize: 40, Commits: 1,
			ActiveDays: 1, ReviewsReceived: 1, Repos: 1,
		},
		{
			Login: "bob", LastActivity: hoursAfter(monday, 4),
			MedianReviewResponse: known(3), PendingReviewWait: 48 * time.Hour,
			Reviews: 1, Approvals: 1, ReviewComments: 1, ActiveDays: 1, Repos: 1, PendingReviews: 1,
		},
	}, stats)
}

func TestListPersonStats_habits(t *testing.T) {
	t.Parallel()

	reworked := &model.PullRequest{
		Repo: "acme/api", Author: "ann", State: model.PullRequestStateMerged,
		CreatedAt: monday, ReadyAt: monday, MergedAt: hoursAfter(monday, 8), Additions: 50,
		Events: []model.Event{
			event(0, model.EventKindReviewRequested, "ann", "bob"),
			event(2, model.EventKindReviewed, "bob", model.ReviewVerdictChangesRequested),
			event(2, model.EventKindReviewComment, "bob", ""),
			event(5, model.EventKindCommit, "ann", ""),
			event(6, model.EventKindReviewed, "cy", model.ReviewVerdictApproved),
			event(7, model.EventKindReviewed, "bob", model.ReviewVerdictApproved),
			event(7, model.EventKindReviewed, "copilot[bot]", model.ReviewVerdictCommented),
		},
	}
	abandoned := &model.PullRequest{
		Repo: "acme/web", Author: "ann", State: model.PullRequestStateClosed,
		CreatedAt: monday, ReadyAt: monday, ClosedAt: hoursAfter(monday, 3), Additions: 450, Deletions: 50,
	}

	stats := ListPersonStats([]*model.PullRequest{reworked, abandoned}, []string{"ann", "bob", "cy"},
		monday.AddDate(0, 0, -7), hoursAfter(monday, 24))
	ann, bob, cy := stats[0], stats[1], stats[2]

	assert.Equal(t, 2, ann.Opened)
	assert.Equal(t, 1, ann.Abandoned)
	assert.Equal(t, 50, ann.LargePercent, "the 500 line pull request is large")
	assert.Equal(t, 0, ann.MergedWithoutChangesPercent)
	assert.Equal(t, Median{Value: 3 * time.Hour, IsKnown: true}, ann.MedianAuthorResponse)
	assert.Equal(t, Median{Value: 2 * time.Hour, IsKnown: true}, ann.MedianFirstReviewWait)
	assert.Equal(t, 3, ann.ReviewsReceived, "the bot review is left out")
	assert.Equal(t, 2, ann.Repos)
	assert.Equal(t, 1, bob.ChangesRequested)
	assert.Equal(t, 1, bob.Approvals)
	assert.Equal(t, 0, bob.SilentApprovals, "bob commented on the diff")
	assert.Equal(t, 1, cy.Approvals)
	assert.Equal(t, 1, cy.SilentApprovals)
}

func TestPercentileOf(t *testing.T) {
	t.Parallel()

	hours := func(values ...int) []time.Duration {
		durations := make([]time.Duration, 0, len(values))
		for _, value := range values {
			durations = append(durations, time.Duration(value)*time.Hour)
		}

		return durations
	}

	cases := []struct {
		name   string
		values []time.Duration
		want   Median
	}{
		{
			name:   "Success ten values",
			values: hours(10, 1, 2, 3, 4, 5, 6, 7, 8, 9),
			want:   Median{Value: 9 * time.Hour, IsKnown: true},
		},
		{name: "Success one value", values: hours(5), want: Median{Value: 5 * time.Hour, IsKnown: true}},
		{name: "Success empty is unknown", want: Median{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, percentileOf(c.values, 90))
		})
	}
}

func TestListPersonStats_window(t *testing.T) {
	t.Parallel()

	stats := ListPersonStats([]*model.PullRequest{reviewedPullRequest()}, []string{"ann", "cy"},
		hoursAfter(monday, 5), hoursAfter(monday, 48))

	assert.Equal(t, 0, stats[0].Opened, "opened before the window")
	assert.Equal(t, 1, stats[0].Merged, "merged inside the window")
	assert.Equal(t, PersonStats{Login: "cy"}, stats[1])
}

func TestSortPersonStats(t *testing.T) {
	t.Parallel()

	known := func(hours int) Median { return Median{Value: time.Duration(hours) * time.Hour, IsKnown: true} }
	stats := []PersonStats{
		{Login: "cy", Merged: 2, MedianCycle: Median{}},
		{Login: "ann", Merged: 5, MedianCycle: known(30)},
		{Login: "bob", Merged: 2, MedianCycle: known(3)},
	}

	cases := []struct {
		name   string
		column Column
		want   []string
	}{
		{name: "Success most merged first, ties by login", column: ColumnMerged, want: []string{"ann", "bob", "cy"}},
		{name: "Success fastest first, unknown last", column: ColumnCycle, want: []string{"bob", "ann", "cy"}},
		{name: "Success unspecified orders by login", column: ColumnUnspecified, want: []string{"ann", "bob", "cy"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			sorted := append([]PersonStats(nil), stats...)
			SortPersonStats(sorted, c.column)

			logins := make([]string, 0, len(sorted))
			for _, s := range sorted {
				logins = append(logins, s.Login)
			}

			assert.Equal(t, c.want, logins)
		})
	}
}

func TestListCheckIns(t *testing.T) {
	t.Parallel()

	now := monday.AddDate(0, 0, 7)
	since := monday.AddDate(0, 0, -21)
	openPR := &model.PullRequest{
		Number: 9, Author: "quiet", State: model.PullRequestStateOpen, CreatedAt: monday, ReadyAt: monday,
	}
	stats := []PersonStats{
		{Login: "busy", LastActivity: now.Add(-time.Hour)},
		{Login: "quiet", LastActivity: monday},
		{Login: "ghost"},
	}

	checkIns := ListCheckIns(stats, []*model.PullRequest{openPR}, since, now, 3)

	assert.Equal(t, []CheckIn{
		{Login: "ghost", QuietWorkingDays: 20},
		{
			Login: "quiet", LastActivity: monday, QuietWorkingDays: 5,
			Blocked: []StuckPullRequest{{
				PullRequest: openPR,
				Blocker:     Blocker{Kind: BlockerKindNoReviewer, Waiting: []string{"quiet"}, Since: monday},
				Age:         7 * 24 * time.Hour,
			}},
		},
	}, checkIns)
}
