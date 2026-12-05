package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func openedAgo(now time.Time, age time.Duration) *model.PullRequest {
	return &model.PullRequest{State: model.PullRequestStateOpen, CreatedAt: now.Add(-age), ReadyAt: now.Add(-age)}
}

func TestListOpenAges(t *testing.T) {
	t.Parallel()

	now := hoursAfter(monday, 24*60)
	merged := openedAgo(now, time.Hour)
	merged.State = model.PullRequestStateMerged
	prs := []*model.PullRequest{
		openedAgo(now, 2*time.Hour),
		openedAgo(now, 24*time.Hour),
		openedAgo(now, 40*24*time.Hour),
		merged,
	}

	ages := ListOpenAges(prs, now)

	day := 24 * time.Hour
	assert.Equal(t, []AgeBucket{
		{Max: day, PullRequests: 1},
		{Min: day, Max: 3 * day, PullRequests: 1},
		{Min: 3 * day, Max: 7 * day},
		{Min: 7 * day, Max: 14 * day},
		{Min: 14 * day, Max: 30 * day},
		{Min: 30 * day, PullRequests: 1},
	}, ages)
}

func TestListBlockerCounts(t *testing.T) {
	t.Parallel()

	awaiting := func() *model.PullRequest {
		return &model.PullRequest{
			State: model.PullRequestStateOpen, CreatedAt: monday, ReadyAt: monday, PendingReviewers: []string{"bob"},
		}
	}
	prs := []*model.PullRequest{
		awaiting(),
		{State: model.PullRequestStateOpen, CreatedAt: monday, IsDraft: true},
		awaiting(),
		reviewedPullRequest(),
	}

	assert.Equal(t, []BlockerCount{
		{Kind: BlockerKindAwaitingReview, PullRequests: 2},
		{Kind: BlockerKindDraft, PullRequests: 1},
	}, ListBlockerCounts(prs))
}

func TestOverviewOf(t *testing.T) {
	t.Parallel()

	closed := &model.PullRequest{
		Author: "cy", State: model.PullRequestStateClosed, CreatedAt: monday, ClosedAt: hoursAfter(monday, 5),
		Events: []model.Event{event(3, model.EventKindReviewed, "dependabot[bot]", model.ReviewVerdictCommented)},
	}
	stats := []PersonStats{{Login: "ann", ActiveDays: 1}, {Login: "cy"}}

	overview := OverviewOf([]*model.PullRequest{reviewedPullRequest(), closed}, stats, monday, hoursAfter(monday, 24))

	assert.Equal(t, Overview{
		MedianCycle:           Median{Value: 10 * time.Hour, IsKnown: true},
		MedianFirstReviewWait: Median{Value: 4 * time.Hour, IsKnown: true},
		Merged:                1,
		Closed:                1,
		Reviews:               1,
		Contributors:          1,
	}, overview)
}
