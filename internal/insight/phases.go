package insight

import (
	"cmp"
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// Phases splits a pull request's life into the spans a reviewer or author
// can act on. Spans still running are measured up to now.
type Phases struct {
	// Draft runs from creation until the pull request asked for review.
	Draft time.Duration
	// FirstReviewWait runs from asking for review until someone other than
	// the author first reviewed.
	FirstReviewWait time.Duration
	// AuthorResponse sums, over every change request, the time until the
	// author pushed or answered.
	AuthorResponse time.Duration
	// MergeWait runs from the last approval until the merge.
	MergeWait time.Duration
	// Cycle runs from creation until the merge.
	Cycle time.Duration
	// ReviewRounds counts the reviews that requested changes.
	ReviewRounds int
	// HasFirstReview reports whether FirstReviewWait has ended.
	HasFirstReview bool
}

// PhasesOf measures pr's phases, counting spans still open up to now.
func PhasesOf(pr *model.PullRequest, now time.Time) Phases {
	end := endOf(pr, now)

	ready := pr.ReadyAt
	if ready.IsZero() {
		return Phases{Draft: end.Sub(pr.CreatedAt), Cycle: end.Sub(pr.CreatedAt)}
	}

	phases := Phases{
		Draft:     ready.Sub(pr.CreatedAt),
		Cycle:     end.Sub(pr.CreatedAt),
		MergeWait: mergeWait(pr),
	}
	if first, ok := firstReviewAfter(pr, ready); ok {
		phases.FirstReviewWait = first.Sub(ready)
		phases.HasFirstReview = true
	} else {
		phases.FirstReviewWait = end.Sub(ready)
	}

	phases.ReviewRounds, phases.AuthorResponse = changeRequests(pr, end)

	return phases
}

func endOf(pr *model.PullRequest, now time.Time) time.Time {
	switch {
	case !pr.MergedAt.IsZero():
		return pr.MergedAt
	case !pr.ClosedAt.IsZero():
		return pr.ClosedAt
	default:
		return now
	}
}

func isReviewBy(event model.Event, author string) bool {
	return event.Kind == model.EventKindReviewed && event.Actor != author
}

func firstReviewAfter(pr *model.PullRequest, after time.Time) (time.Time, bool) {
	for _, event := range pr.Events {
		if isReviewBy(event, pr.Author) && !event.At.Before(after) {
			return event.At, true
		}
	}

	return time.Time{}, false
}

func isAuthorResponse(event model.Event, author string) bool {
	if event.Actor != author {
		return false
	}

	return event.Kind == model.EventKindCommit || event.Kind == model.EventKindComment ||
		event.Kind == model.EventKindReviewComment
}

func changeRequests(pr *model.PullRequest, end time.Time) (int, time.Duration) {
	var (
		rounds   int
		response time.Duration
		pending  time.Time
	)

	for _, event := range pr.Events {
		switch {
		case isReviewBy(event, pr.Author) && event.Subject == model.ReviewVerdictChangesRequested:
			rounds++

			if pending.IsZero() {
				pending = event.At
			}
		case !pending.IsZero() && isAuthorResponse(event, pr.Author):
			response += event.At.Sub(pending)
			pending = time.Time{}
		}
	}

	if !pending.IsZero() {
		response += end.Sub(pending)
	}

	return rounds, response
}

func mergeWait(pr *model.PullRequest) time.Duration {
	if pr.MergedAt.IsZero() {
		return 0
	}

	var lastApproval time.Time

	for _, event := range pr.Events {
		if isReviewBy(event, pr.Author) && event.Subject == model.ReviewVerdictApproved {
			lastApproval = event.At
		}
	}

	if lastApproval.IsZero() {
		return 0
	}

	return pr.MergedAt.Sub(lastApproval)
}

// BlockerKind is why an open pull request is not moving.
type BlockerKind int

// Reasons an open pull request is not moving.
const (
	// BlockerKindUnspecified has a verdict whose ReviewedCode is not known yet.
	BlockerKindUnspecified BlockerKind = iota
	// BlockerKindDraft is still a draft.
	BlockerKindDraft
	// BlockerKindNoReviewer asks for review from nobody.
	BlockerKindNoReviewer
	// BlockerKindAwaitingReview waits for requested reviewers.
	BlockerKindAwaitingReview
	// BlockerKindChecksFailing has a red CI on its head commit.
	BlockerKindChecksFailing
	// BlockerKindAwaitingAuthor has a change request nobody answered.
	BlockerKindAwaitingAuthor
	// BlockerKindAwaitingMerge is approved and not merged.
	BlockerKindAwaitingMerge
)

// String describes the blocker for people.
func (k BlockerKind) String() string {
	switch k {
	case BlockerKindDraft:
		return "draft"
	case BlockerKindNoReviewer:
		return "review not requested"
	case BlockerKindAwaitingReview:
		return "waiting for review"
	case BlockerKindChecksFailing:
		return "CI failing"
	case BlockerKindAwaitingAuthor:
		return "changes requested, waiting on author"
	case BlockerKindAwaitingMerge:
		return "approved, not merged"
	case BlockerKindUnspecified:
		return "unknown"
	default:
		return "unknown"
	}
}

// Blocker is why an open pull request is not moving and who can unblock it.
type Blocker struct {
	Since time.Time
	// Waiting are the people the pull request waits on.
	Waiting []string
	Kind    BlockerKind
}

// BlockerOf decides what an open pull request waits for. Failing checks
// win over review state, since nobody reviews a red pull request.
func BlockerOf(pr *model.PullRequest) Blocker {
	sinceUpdate := latest(pr.ReadyAt, lastPush(pr))
	switch {
	case pr.IsDraft || pr.ReadyAt.IsZero():
		return Blocker{Kind: BlockerKindDraft, Waiting: []string{pr.Author}, Since: pr.CreatedAt}
	case pr.Checks == model.CheckStateFailure:
		return Blocker{Kind: BlockerKindChecksFailing, Waiting: []string{pr.Author}, Since: sinceUpdate}
	}

	if request, ok := standingReview(pr, model.ReviewVerdictChangesRequested); ok {
		return blockerOfReview(pr, request, BlockerKindAwaitingAuthor)
	}

	if len(pr.PendingReviewers) > 0 {
		since := lastEvent(pr, func(e model.Event) bool { return e.Kind == model.EventKindReviewRequested })

		return Blocker{
			Kind:    BlockerKindAwaitingReview,
			Waiting: slices.Clone(pr.PendingReviewers),
			Since:   latest(since, sinceUpdate),
		}
	}

	if approval, ok := standingReview(pr, model.ReviewVerdictApproved); ok {
		return blockerOfReview(pr, approval, BlockerKindAwaitingMerge)
	}

	return Blocker{Kind: BlockerKindNoReviewer, Waiting: []string{pr.Author}, Since: sinceUpdate}
}

// blockerOfReview names nobody when review may have been answered by an
// amend or a rebase teampulse has not read yet.
func blockerOfReview(pr *model.PullRequest, review model.Event, kind BlockerKind) Blocker {
	if review.ReviewedCode == model.ReviewedCodeUnspecified {
		return Blocker{Kind: BlockerKindUnspecified, Waiting: []string{}, Since: review.At}
	}

	return Blocker{Kind: kind, Waiting: []string{pr.Author}, Since: review.At}
}

// standingReview finds the newest review giving verdict that is its
// reviewer's latest verdict, on the latest code, and that its reviewer was
// not asked to give again.
func standingReview(pr *model.PullRequest, verdict string) (model.Event, bool) {
	decided := map[string]bool{}

	for _, event := range slices.Backward(pr.Events) {
		if !isReviewBy(event, pr.Author) || !isVerdict(event.Subject) || decided[event.Actor] {
			continue
		}

		decided[event.Actor] = true

		if event.Subject == verdict && !hasNewerCode(pr, event) && !slices.Contains(pr.PendingReviewers, event.Actor) {
			return event, true
		}
	}

	return model.Event{}, false
}

// isVerdict leaves out comment reviews: GitHub keeps the reviewer's earlier
// verdict standing after one.
func isVerdict(subject string) bool {
	return subject == model.ReviewVerdictApproved || subject == model.ReviewVerdictChangesRequested ||
		subject == model.ReviewVerdictDismissed
}

func hasNewerCode(pr *model.PullRequest, review model.Event) bool {
	switch review.ReviewedCode {
	case model.ReviewedCodeCurrent:
		return false
	case model.ReviewedCodeOutdated:
		return true
	default:
		return lastPush(pr).After(review.At)
	}
}

// lastPush is the latest time pr is known to have changed at. GitHub dates
// commits, not pushes, so a push that left only older dates counts from the
// last review made before it.
func lastPush(pr *model.PullRequest) time.Time {
	return lastEvent(pr, func(e model.Event) bool {
		return e.Kind == model.EventKindCommit || e.ReviewedCode == model.ReviewedCodeOutdated
	})
}

// LastReviewRequest is when login was last asked to review pr, or pr's
// creation when the timeline holds no such request.
func LastReviewRequest(pr *model.PullRequest, login string) time.Time {
	requested := lastEvent(pr, func(e model.Event) bool {
		return e.Kind == model.EventKindReviewRequested && e.Subject == login
	})
	if requested.IsZero() {
		return pr.CreatedAt
	}

	return requested
}

func lastEvent(pr *model.PullRequest, matches func(model.Event) bool) time.Time {
	for _, v := range slices.Backward(pr.Events) {
		if matches(v) {
			return v.At
		}
	}

	return time.Time{}
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// StuckPullRequest is an open pull request with what it waits for.
type StuckPullRequest struct {
	PullRequest *model.PullRequest
	Blocker     Blocker
	Age         time.Duration
}

// ListStuck lists the open pull requests whose blocker is at least minAge
// old, oldest blocker first. Drafts are left out: nobody else can unblock them.
func ListStuck(prs []*model.PullRequest, now time.Time, minAge time.Duration) []StuckPullRequest {
	var stuck []StuckPullRequest

	for _, pr := range prs {
		if !pr.IsOpen() {
			continue
		}

		blocker := BlockerOf(pr)

		age := now.Sub(blocker.Since)
		if blocker.Kind == BlockerKindDraft || age < minAge {
			continue
		}

		stuck = append(stuck, StuckPullRequest{PullRequest: pr, Blocker: blocker, Age: age})
	}

	slices.SortFunc(stuck, func(a, b StuckPullRequest) int {
		return cmp.Compare(b.Age, a.Age)
	})

	return stuck
}

// CountStuck counts the pull requests of stuck that are blocked, leaving out
// those nobody was asked to review: asking is their author's next step, not
// a block.
func CountStuck(stuck []StuckPullRequest) int {
	count := 0

	for _, s := range stuck {
		if s.Blocker.Kind != BlockerKindNoReviewer {
			count++
		}
	}

	return count
}
