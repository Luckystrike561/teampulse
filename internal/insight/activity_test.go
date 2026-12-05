package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

var utcMinus5 = time.FixedZone("UTC-5", -5*60*60)

func activityPullRequests() []*model.PullRequest {
	return []*model.PullRequest{
		{
			Author:    "ann",
			State:     model.PullRequestStateMerged,
			CreatedAt: hoursAfter(monday, 16),
			ReadyAt:   hoursAfter(monday, 16),
			MergedAt:  hoursAfter(monday, 40),
			Events: []model.Event{
				event(18, model.EventKindComment, "renovate[bot]", ""),
				event(20, model.EventKindReviewed, "bob", model.ReviewVerdictApproved),
				event(21, model.EventKindReviewed, "ann", model.ReviewVerdictCommented),
				event(40, model.EventKindMerged, "ann", ""),
			},
		},
		{
			Author:    "bob",
			State:     model.PullRequestStateClosed,
			CreatedAt: hoursAfter(monday, -24),
			ClosedAt:  hoursAfter(monday, 70),
			Events:    []model.Event{event(70, model.EventKindComment, "bob", "")},
		},
	}
}

func TestListBuckets(t *testing.T) {
	t.Parallel()

	timeline := Timeline{Since: monday, Now: hoursAfter(monday, 84), Location: utcMinus5, Days: 1}
	day := func(offset int) time.Time { return time.Date(2026, time.October, 5+offset, 0, 0, 0, 0, utcMinus5) }
	cycle := Median{Value: 24 * time.Hour, IsKnown: true}

	cases := []struct {
		name     string
		login    string
		timeline Timeline
		want     []Bucket
	}{
		{
			name:     "Success everyone by local day",
			timeline: timeline,
			want: []Bucket{
				{Start: day(0), Opened: 1, Actions: 1},
				{Start: day(1), MedianCycle: cycle, Merged: 1, Reviews: 1, Actions: 3},
				{Start: day(2)},
				{Start: day(3), Closed: 1, Actions: 1},
			},
		},
		{
			name:     "Success one person",
			login:    "bob",
			timeline: timeline,
			want: []Bucket{
				{Start: day(0)},
				{Start: day(1), Reviews: 1, Actions: 1},
				{Start: day(2)},
				{Start: day(3), Closed: 1, Actions: 1},
			},
		},
		{
			name:     "Success a week per bucket",
			timeline: Timeline{Since: timeline.Since, Now: timeline.Now, Location: utcMinus5, Days: 7},
			want: []Bucket{
				{Start: day(0), MedianCycle: cycle, Opened: 1, Merged: 1, Closed: 1, Reviews: 1, Actions: 5},
			},
		},
		{
			name:     "Success now before since",
			timeline: Timeline{Since: timeline.Now, Now: timeline.Since, Location: utcMinus5, Days: 1},
			want:     []Bucket{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, ListBuckets(activityPullRequests(), c.login, c.timeline))
		})
	}
}

func TestHeatmapOf(t *testing.T) {
	t.Parallel()

	var want Heatmap

	want[0][20] = 1
	want[1][0] = 1
	want[1][1] = 1
	want[1][20] = 1
	want[3][2] = 1

	assert.Equal(t, want, HeatmapOf(activityPullRequests(), "", monday, hoursAfter(monday, 84), utcMinus5))
}

func TestBucketDaysFor(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 1, BucketDaysFor(31))
	assert.Equal(t, 7, BucketDaysFor(32))
}
