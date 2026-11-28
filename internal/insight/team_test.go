package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func reviewedBy(author string, reviewers ...string) *model.PullRequest {
	pr := &model.PullRequest{Author: author, State: model.PullRequestStateOpen, CreatedAt: monday, ReadyAt: monday}
	for i, reviewer := range reviewers {
		pr.Events = append(pr.Events, event(i+1, model.EventKindReviewed, reviewer, model.ReviewVerdictCommented))
	}

	return pr
}

func TestListReviewPairs(t *testing.T) {
	t.Parallel()

	prs := []*model.PullRequest{
		reviewedBy("ann", "bob", "bob", "ann", "renovate[bot]"),
		reviewedBy("cy", "bob"),
		reviewedBy("bob", "ann"),
	}

	pairs := ListReviewPairs(prs, monday, hoursAfter(monday, 24))

	assert.Equal(t, []ReviewPair{
		{Reviewer: "bob", Author: "ann", Reviews: 2},
		{Reviewer: "ann", Author: "bob", Reviews: 1},
		{Reviewer: "bob", Author: "cy", Reviews: 1},
	}, pairs)
	assert.Equal(t, []ReviewCount{{Login: "bob", Reviews: 2}}, ListReviewersOf(pairs, "ann"))
	assert.Equal(t, []ReviewCount{{Login: "ann", Reviews: 2}, {Login: "cy", Reviews: 1}},
		ListAuthorsReviewedBy(pairs, "bob"))
}

func TestBusFactorOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		contributions []Contribution
		want          int
	}{
		{name: "Success one person does most", contributions: []Contribution{{"a", 6}, {"b", 3}, {"c", 1}}, want: 1},
		{name: "Success evenly shared", contributions: []Contribution{{"a", 3}, {"b", 3}, {"c", 3}, {"d", 3}}, want: 2},
		{name: "Success nobody", want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, busFactorOf(c.contributions))
		})
	}
}

func TestOffHoursPercent(t *testing.T) {
	t.Parallel()

	saturday := monday.AddDate(0, 0, 5)
	pr := &model.PullRequest{
		Author: "ann", CreatedAt: monday,
		Events: []model.Event{
			event(2, model.EventKindCommit, "ann", ""),
			event(13, model.EventKindCommit, "ann", ""),
			{At: saturday, Kind: model.EventKindComment, Actor: "ann"},
			event(5, model.EventKindComment, "bob", ""),
		},
	}
	since, now := monday.AddDate(0, 0, -1), saturday.Add(time.Hour)

	cases := []struct {
		name string
		loc  *time.Location
		want int
	}{
		{name: "Success late evening and weekend are off-hours", loc: time.UTC, want: 50},
		{name: "Success early morning in a western time zone", loc: time.FixedZone("UTC-5", -5*60*60), want: 75},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, OffHoursPercent([]*model.PullRequest{pr}, "ann", since, now, c.loc))
		})
	}
}

func TestPreviousStatsByLogin(t *testing.T) {
	t.Parallel()

	now := monday.AddDate(0, 0, 14)
	since := monday.AddDate(0, 0, 7)
	current := []PersonStats{{Login: "ann"}, {Login: "cy"}}

	previous := PreviousStatsByLogin([]*model.PullRequest{reviewedPullRequest()}, current, since, now)

	assert.Equal(t, 1, previous["ann"].Merged, "merged in the week before since")
	assert.Equal(t, PersonStats{Login: "cy"}, previous["cy"])
}

func TestListUpdatedSince(t *testing.T) {
	t.Parallel()

	since := monday.AddDate(0, 0, 7)
	old := &model.PullRequest{ID: "old", State: model.PullRequestStateMerged, UpdatedAt: monday}
	open := &model.PullRequest{ID: "open", State: model.PullRequestStateOpen, UpdatedAt: monday}
	fresh := &model.PullRequest{ID: "fresh", State: model.PullRequestStateMerged, UpdatedAt: since}

	assert.Equal(t, []*model.PullRequest{open, fresh}, ListUpdatedSince([]*model.PullRequest{old, open, fresh}, since))
}
