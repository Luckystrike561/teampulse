// Package model holds the pull request activity teampulse collects from
// GitHub, independent of where it is stored or how it is fetched.
package model

import "time"

const unspecifiedName = "unspecified"

// PullRequestState is the lifecycle state GitHub reports for a pull request.
type PullRequestState int

// Lifecycle states of a pull request.
const (
	PullRequestStateUnspecified PullRequestState = iota
	PullRequestStateOpen
	PullRequestStateMerged
	PullRequestStateClosed
)

// String returns the lowercase name stored and shown for the state.
func (s PullRequestState) String() string {
	switch s {
	case PullRequestStateOpen:
		return "open"
	case PullRequestStateMerged:
		return "merged"
	case PullRequestStateClosed:
		return "closed"
	default:
		return unspecifiedName
	}
}

// ParsePullRequestState is the inverse of PullRequestState.String.
func ParsePullRequestState(s string) PullRequestState {
	for state := PullRequestStateOpen; state <= PullRequestStateClosed; state++ {
		if state.String() == s {
			return state
		}
	}

	return PullRequestStateUnspecified
}

// CheckState is the combined CI state of a pull request's head commit.
type CheckState int

// Combined CI states of a head commit.
const (
	CheckStateUnspecified CheckState = iota
	CheckStatePending
	CheckStateSuccess
	CheckStateFailure
)

// String returns the lowercase name stored and shown for the state.
func (s CheckState) String() string {
	switch s {
	case CheckStatePending:
		return "pending"
	case CheckStateSuccess:
		return "success"
	case CheckStateFailure:
		return "failure"
	default:
		return unspecifiedName
	}
}

// ParseCheckState is the inverse of CheckState.String.
func ParseCheckState(s string) CheckState {
	for state := CheckStatePending; state <= CheckStateFailure; state++ {
		if state.String() == s {
			return state
		}
	}

	return CheckStateUnspecified
}

// EventKind is what happened on a pull request at one point in time.
type EventKind int

// Events recorded on a pull request.
const (
	EventKindUnspecified EventKind = iota
	// EventKindReadyForReview marks a draft as ready for review.
	EventKindReadyForReview
	// EventKindReviewRequested asks Subject for a review.
	EventKindReviewRequested
	// EventKindReviewed is a submitted review; Subject holds its verdict.
	EventKindReviewed
	// EventKindReviewComment is one comment inside a review or on a diff line.
	EventKindReviewComment
	// EventKindComment is a conversation comment.
	EventKindComment
	// EventKindCommit is a commit pushed to the pull request.
	EventKindCommit
	// EventKindMerged is the merge itself.
	EventKindMerged
)

// String returns the lowercase name stored for the kind.
func (k EventKind) String() string {
	switch k {
	case EventKindReadyForReview:
		return "ready_for_review"
	case EventKindReviewRequested:
		return "review_requested"
	case EventKindReviewed:
		return "reviewed"
	case EventKindReviewComment:
		return "review_comment"
	case EventKindComment:
		return "comment"
	case EventKindCommit:
		return "commit"
	case EventKindMerged:
		return "merged"
	default:
		return unspecifiedName
	}
}

// ParseEventKind is the inverse of EventKind.String.
func ParseEventKind(s string) EventKind {
	for kind := EventKindReadyForReview; kind <= EventKindMerged; kind++ {
		if kind.String() == s {
			return kind
		}
	}

	return EventKindUnspecified
}

// ReviewedCode is whether a review was made on the code its pull request
// still holds.
type ReviewedCode int

// Whether the code a review was made on is still the latest.
const (
	// ReviewedCodeUnspecified is any other event, or a review stored before
	// teampulse read which commit it was made on.
	ReviewedCodeUnspecified ReviewedCode = iota
	// ReviewedCodeCurrent is a review of the head commit.
	ReviewedCodeCurrent
	// ReviewedCodeOutdated is a review of a commit that is no longer the
	// head: someone pushed, amended or rebased.
	ReviewedCodeOutdated
)

// String returns the lowercase name stored for the state.
func (c ReviewedCode) String() string {
	switch c {
	case ReviewedCodeCurrent:
		return "current"
	case ReviewedCodeOutdated:
		return "outdated"
	default:
		return unspecifiedName
	}
}

// ParseReviewedCode is the inverse of ReviewedCode.String.
func ParseReviewedCode(s string) ReviewedCode {
	for code := ReviewedCodeCurrent; code <= ReviewedCodeOutdated; code++ {
		if code.String() == s {
			return code
		}
	}

	return ReviewedCodeUnspecified
}

// Review verdicts carried in Event.Subject for EventKindReviewed.
const (
	ReviewVerdictApproved         = "APPROVED"
	ReviewVerdictChangesRequested = "CHANGES_REQUESTED"
	ReviewVerdictCommented        = "COMMENTED"
	// ReviewVerdictDismissed replaces the verdict of a dismissed review.
	ReviewVerdictDismissed = "DISMISSED"
)

// Event is one timeline entry of a pull request.
type Event struct {
	At    time.Time
	Kind  EventKind
	Actor string
	// Subject is the requested reviewer for EventKindReviewRequested and
	// the verdict for EventKindReviewed. Empty otherwise.
	Subject string
	// ReviewedCode is set for EventKindReviewed only.
	ReviewedCode ReviewedCode
}

// SyncedRange is a stretch of time over which every pull request updated in
// a scope has been read.
type SyncedRange struct {
	From time.Time
	To   time.Time
	// IsCaughtUp says To was the present when the sync read it, not the end
	// of one of the steps leading there.
	IsCaughtUp bool
}

// PullRequestRef names a pull request on GitHub.
type PullRequestRef struct {
	Repo   string
	Number int
}

// PullRequest is a pull request with the timeline teampulse derives its
// metrics from.
type PullRequest struct {
	CreatedAt time.Time
	// ReadyAt is when the pull request first asked for review: its creation,
	// or the ready-for-review event of a draft. Zero while still a draft.
	ReadyAt   time.Time
	MergedAt  time.Time
	ClosedAt  time.Time
	UpdatedAt time.Time

	ID     string
	Repo   string
	Title  string
	URL    string
	Author string

	Number       int
	Additions    int
	Deletions    int
	ChangedFiles int

	State   PullRequestState
	Checks  CheckState
	IsDraft bool

	// PendingReviewers are the reviewers requested and not yet reviewed.
	PendingReviewers []string
	// Events are sorted by time, oldest first.
	Events []Event
	// HasUnreadEvents says Events holds only the start of the timeline.
	HasUnreadEvents bool
}

// Size is the number of changed lines.
func (p *PullRequest) Size() int {
	return p.Additions + p.Deletions
}

// IsOpen reports whether the pull request is neither merged nor closed.
func (p *PullRequest) IsOpen() bool {
	return p.State == PullRequestStateOpen
}
