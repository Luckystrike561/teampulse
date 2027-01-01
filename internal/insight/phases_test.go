package insight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Luckystrike561/teampulse/internal/model"
)

var monday = time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)

func hoursAfter(start time.Time, hours int) time.Time {
	return start.Add(time.Duration(hours) * time.Hour)
}

func event(hours int, kind model.EventKind, actor, subject string) model.Event {
	return model.Event{At: hoursAfter(monday, hours), Kind: kind, Actor: actor, Subject: subject}
}

func review(hours int, actor, verdict string, code model.ReviewedCode) model.Event {
	reviewed := event(hours, model.EventKindReviewed, actor, verdict)
	reviewed.ReviewedCode = code

	return reviewed
}

func TestPhasesOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		pr   *model.PullRequest
		want Phases
	}{
		{
			name: "Success merged after one change request",
			pr: &model.PullRequest{
				Author:    "ann",
				State:     model.PullRequestStateMerged,
				CreatedAt: monday,
				ReadyAt:   hoursAfter(monday, 2),
				MergedAt:  hoursAfter(monday, 30),
				Events: []model.Event{
					event(2, model.EventKindReadyForReview, "ann", ""),
					event(6, model.EventKindReviewed, "bob", model.ReviewVerdictChangesRequested),
					event(10, model.EventKindCommit, "ann", ""),
					event(20, model.EventKindReviewed, "bob", model.ReviewVerdictApproved),
				},
			},
			want: Phases{
				Draft:           2 * time.Hour,
				FirstReviewWait: 4 * time.Hour,
				AuthorResponse:  4 * time.Hour,
				MergeWait:       10 * time.Hour,
				Cycle:           30 * time.Hour,
				ReviewRounds:    1,
				HasFirstReview:  true,
			},
		},
		{
			name: "Success open without review counts up to now",
			pr: &model.PullRequest{
				Author:    "ann",
				State:     model.PullRequestStateOpen,
				CreatedAt: monday,
				ReadyAt:   monday,
				Events:    []model.Event{event(1, model.EventKindReviewed, "ann", model.ReviewVerdictCommented)},
			},
			want: Phases{FirstReviewWait: 48 * time.Hour, Cycle: 48 * time.Hour},
		},
		{
			name: "Success open draft is all draft",
			pr: &model.PullRequest{
				Author:    "ann",
				State:     model.PullRequestStateOpen,
				IsDraft:   true,
				CreatedAt: monday,
			},
			want: Phases{Draft: 48 * time.Hour, Cycle: 48 * time.Hour},
		},
		{
			name: "Success unanswered change request runs until now",
			pr: &model.PullRequest{
				Author:    "ann",
				State:     model.PullRequestStateOpen,
				CreatedAt: monday,
				ReadyAt:   monday,
				Events: []model.Event{
					event(8, model.EventKindReviewed, "bob", model.ReviewVerdictChangesRequested),
					event(9, model.EventKindReviewed, "cy", model.ReviewVerdictChangesRequested),
				},
			},
			want: Phases{
				FirstReviewWait: 8 * time.Hour,
				AuthorResponse:  40 * time.Hour,
				Cycle:           48 * time.Hour,
				ReviewRounds:    2,
				HasFirstReview:  true,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, PhasesOf(c.pr, hoursAfter(monday, 48)))
		})
	}
}

func TestBlockerOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		pr   *model.PullRequest
		want Blocker
	}{
		{
			name: "Success draft waits on author",
			pr:   &model.PullRequest{Author: "ann", IsDraft: true, CreatedAt: monday},
			want: Blocker{Kind: BlockerKindDraft, Waiting: []string{"ann"}, Since: monday},
		},
		{
			name: "Success failing checks win over pending reviewers",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Checks: model.CheckStateFailure, PendingReviewers: []string{"bob"},
				Events: []model.Event{event(3, model.EventKindCommit, "ann", "")},
			},
			want: Blocker{Kind: BlockerKindChecksFailing, Waiting: []string{"ann"}, Since: hoursAfter(monday, 3)},
		},
		{
			name: "Success change request after last push waits on author",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday, PendingReviewers: []string{"cy"},
				Events: []model.Event{
					event(1, model.EventKindCommit, "ann", ""),
					review(5, "bob", model.ReviewVerdictChangesRequested, model.ReviewedCodeCurrent),
				},
			},
			want: Blocker{Kind: BlockerKindAwaitingAuthor, Waiting: []string{"ann"}, Since: hoursAfter(monday, 5)},
		},
		{
			name: "Success push after change request waits on reviewers again",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday, PendingReviewers: []string{"bob"},
				Events: []model.Event{
					review(5, "bob", model.ReviewVerdictChangesRequested, model.ReviewedCodeOutdated),
					event(7, model.EventKindCommit, "ann", ""),
					event(8, model.EventKindReviewRequested, "ann", "bob"),
				},
			},
			want: Blocker{Kind: BlockerKindAwaitingReview, Waiting: []string{"bob"}, Since: hoursAfter(monday, 8)},
		},
		{
			name: "Success approval after last push waits for merge",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Events: []model.Event{review(4, "bob", model.ReviewVerdictApproved, model.ReviewedCodeCurrent)},
			},
			want: Blocker{Kind: BlockerKindAwaitingMerge, Waiting: []string{"ann"}, Since: hoursAfter(monday, 4)},
		},
		{
			name: "Success dismissed approval does not bring back the request it replaced",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Events: []model.Event{
					review(3, "bob", model.ReviewVerdictChangesRequested, model.ReviewedCodeCurrent),
					review(4, "bob", model.ReviewVerdictDismissed, model.ReviewedCodeCurrent),
				},
			},
			want: Blocker{Kind: BlockerKindNoReviewer, Waiting: []string{"ann"}, Since: monday},
		},
		{
			name: "Success comment on a renewed request keeps the change request",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Events: []model.Event{
					review(3, "bob", model.ReviewVerdictChangesRequested, model.ReviewedCodeCurrent),
					event(4, model.EventKindReviewRequested, "ann", "bob"),
					review(5, "bob", model.ReviewVerdictCommented, model.ReviewedCodeCurrent),
				},
			},
			want: Blocker{Kind: BlockerKindAwaitingAuthor, Waiting: []string{"ann"}, Since: hoursAfter(monday, 3)},
		},
		{
			name: "Success amend after an approval needs a new review",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Events: []model.Event{review(4, "cy", model.ReviewVerdictApproved, model.ReviewedCodeOutdated)},
			},
			want: Blocker{Kind: BlockerKindNoReviewer, Waiting: []string{"ann"}, Since: hoursAfter(monday, 4)},
		},
		{
			name: "Success verdict stored before the upgrade names nobody",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday,
				Events: []model.Event{
					event(1, model.EventKindCommit, "ann", ""),
					event(4, model.EventKindReviewed, "bob", model.ReviewVerdictChangesRequested),
				},
			},
			want: Blocker{Kind: BlockerKindUnspecified, Waiting: []string{}, Since: hoursAfter(monday, 4)},
		},
		{
			name: "Success verdict stored before the upgrade with a newer commit is outdated",
			pr: &model.PullRequest{
				Author: "ann", CreatedAt: monday, ReadyAt: monday, PendingReviewers: []string{"cy"},
				Events: []model.Event{
					event(4, model.EventKindReviewed, "bob", model.ReviewVerdictChangesRequested),
					event(6, model.EventKindCommit, "ann", ""),
				},
			},
			want: Blocker{Kind: BlockerKindAwaitingReview, Waiting: []string{"cy"}, Since: hoursAfter(monday, 6)},
		},
		{
			name: "Success nobody asked to review",
			pr:   &model.PullRequest{Author: "ann", CreatedAt: monday, ReadyAt: hoursAfter(monday, 1)},
			want: Blocker{Kind: BlockerKindNoReviewer, Waiting: []string{"ann"}, Since: hoursAfter(monday, 1)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, BlockerOf(c.pr))
		})
	}
}

func TestListStuck(t *testing.T) {
	t.Parallel()

	open := func(number, readyHours int) *model.PullRequest {
		return &model.PullRequest{
			Number: number, Author: "ann", State: model.PullRequestStateOpen,
			CreatedAt: monday, ReadyAt: hoursAfter(monday, readyHours),
		}
	}
	draft := open(4, 0)
	draft.IsDraft = true
	merged := open(5, 0)
	merged.State = model.PullRequestStateMerged

	stuck := ListStuck([]*model.PullRequest{open(1, 20), open(2, 0), open(3, 40), draft, merged},
		hoursAfter(monday, 48), 24*time.Hour)

	numbers := make([]int, 0, len(stuck))
	for _, s := range stuck {
		numbers = append(numbers, s.PullRequest.Number)
	}

	assert.Equal(t, []int{2, 1}, numbers)
}

func TestBlockerKind_String(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		kind BlockerKind
		want string
	}{
		{name: "Success draft", kind: BlockerKindDraft, want: "draft"},
		{name: "Success no reviewer", kind: BlockerKindNoReviewer, want: "review not requested"},
		{name: "Success awaiting review", kind: BlockerKindAwaitingReview, want: "waiting for review"},
		{name: "Success checks failing", kind: BlockerKindChecksFailing, want: "CI failing"},
		{name: "Success awaiting author", kind: BlockerKindAwaitingAuthor, want: "changes requested, waiting on author"},
		{name: "Success awaiting merge", kind: BlockerKindAwaitingMerge, want: "approved, not merged"},
		{name: "Success unspecified", kind: BlockerKindUnspecified, want: "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, c.kind.String())
		})
	}
}

func TestCountStuck(t *testing.T) {
	t.Parallel()

	stuckOn := func(kind BlockerKind) StuckPullRequest {
		return StuckPullRequest{Blocker: Blocker{Kind: kind}}
	}

	cases := []struct {
		name  string
		stuck []StuckPullRequest
		want  int
	}{
		{name: "Success nothing stuck", want: 0},
		{
			name:  "Success review not requested is left out",
			stuck: []StuckPullRequest{stuckOn(BlockerKindNoReviewer), stuckOn(BlockerKindNoReviewer)},
			want:  0,
		},
		{
			name: "Success every other blocker counts",
			stuck: []StuckPullRequest{
				stuckOn(BlockerKindAwaitingReview),
				stuckOn(BlockerKindNoReviewer),
				stuckOn(BlockerKindChecksFailing),
				stuckOn(BlockerKindAwaitingAuthor),
				stuckOn(BlockerKindNoReviewer),
				stuckOn(BlockerKindAwaitingMerge),
			},
			want: 4,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, CountStuck(c.stuck))
		})
	}
}
