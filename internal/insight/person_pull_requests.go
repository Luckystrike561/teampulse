package insight

import (
	"cmp"
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// AuthoredPullRequest is a pull request with its phases and, while open,
// what it waits for.
type AuthoredPullRequest struct {
	PullRequest *model.PullRequest
	Phases      Phases
	Blocker     Blocker
}

// ListAuthored lists the pull requests login opened that are open or were
// updated since since, open ones first, then most recently updated.
func ListAuthored(prs []*model.PullRequest, login string, since, now time.Time) []AuthoredPullRequest {
	var authored []AuthoredPullRequest

	for _, pr := range prs {
		if pr.Author != login || (!pr.IsOpen() && pr.UpdatedAt.Before(since)) {
			continue
		}

		row := AuthoredPullRequest{PullRequest: pr, Phases: PhasesOf(pr, now)}
		if pr.IsOpen() {
			row.Blocker = BlockerOf(pr)
		}

		authored = append(authored, row)
	}

	slices.SortStableFunc(authored, func(a, b AuthoredPullRequest) int {
		if a.PullRequest.IsOpen() != b.PullRequest.IsOpen() {
			if a.PullRequest.IsOpen() {
				return -1
			}

			return 1
		}

		return b.PullRequest.UpdatedAt.Compare(a.PullRequest.UpdatedAt)
	})

	return authored
}

// ListAwaitingReview lists the open pull requests waiting on login's
// review, longest waiting first. Drafts are included: a review request on a
// draft is still a request the reviewer sees in their queue.
func ListAwaitingReview(prs []*model.PullRequest, login string, now time.Time) []StuckPullRequest {
	var waiting []StuckPullRequest

	for _, pr := range prs {
		if !pr.IsOpen() || !slices.Contains(pr.PendingReviewers, login) {
			continue
		}

		requested := LastReviewRequest(pr, login)
		waiting = append(waiting, StuckPullRequest{
			PullRequest: pr,
			Blocker:     Blocker{Kind: BlockerKindAwaitingReview, Waiting: []string{login}, Since: requested},
			Age:         now.Sub(requested),
		})
	}

	slices.SortFunc(waiting, func(a, b StuckPullRequest) int { return cmp.Compare(b.Age, a.Age) })

	return waiting
}
