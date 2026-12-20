package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestListRepoStats(t *testing.T) {
	t.Parallel()

	api := reviewedPullRequest()
	api.Repo = "acme/api"

	prs := []*model.PullRequest{
		api,
		{
			Repo:             "acme/web",
			Author:           "cy",
			State:            model.PullRequestStateOpen,
			CreatedAt:        monday,
			ReadyAt:          monday,
			PendingReviewers: []string{"ann"},
			Events: []model.Event{
				event(1, model.EventKindReviewRequested, "cy", "ann"),
				event(2, model.EventKindComment, "dependabot[bot]", ""),
				event(-48, model.EventKindComment, "old", ""),
			},
		},
		{
			Repo:      "acme/web",
			Author:    "dee",
			State:     model.PullRequestStateOpen,
			CreatedAt: hoursAfter(monday, 1),
			ReadyAt:   hoursAfter(monday, 1),
		},
	}

	got := ListRepoStats(prs, hoursAfter(monday, -24), hoursAfter(monday, 72), time.Hour)

	assert.Equal(t, []RepoStats{
		{
			Repo:         "acme/api",
			LastActivity: hoursAfter(monday, 10),
			MedianCycle:  Median{Value: 10 * time.Hour, IsKnown: true},
			Contributors: []Contribution{{Login: "ann", Actions: 3}, {Login: "bob", Actions: 2}},
			Merged:       1,
			BusFactor:    1,
		},
		{
			Repo:         "acme/web",
			LastActivity: hoursAfter(monday, 2),
			Contributors: []Contribution{{Login: "cy", Actions: 1}, {Login: "dee", Actions: 1}},
			Open:         2,
			Stuck:        1,
			BusFactor:    1,
		},
	}, got)
}
