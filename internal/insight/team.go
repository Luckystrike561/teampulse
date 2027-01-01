package insight

import (
	"cmp"
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// Off-hours are weekends and the hours outside [workdayStartHour,
// workdayEndHour) in the team's time zone.
const (
	workdayStartHour = 8
	workdayEndHour   = 20
)

// ListUpdatedSince keeps the pull requests open now or updated at or after
// since, the rule the store reads a window with.
func ListUpdatedSince(prs []*model.PullRequest, since time.Time) []*model.PullRequest {
	kept := make([]*model.PullRequest, 0, len(prs))
	for _, pr := range prs {
		if pr.IsOpen() || !pr.UpdatedAt.Before(since) {
			kept = append(kept, pr)
		}
	}

	return kept
}

// PreviousSince is the start of the window as long as [since, now] that
// ends at since.
func PreviousSince(since, now time.Time) time.Time {
	return since.Add(-now.Sub(since))
}

// CoversPreviousWindow reports whether ranges, one per scope, all hold the
// window as long as [since, now] that ends at since, so that comparing the
// two windows means something. A scope still catching up does not count: the
// weeks it has not read yet would look like a drop.
func CoversPreviousWindow(ranges []model.SyncedRange, since, now time.Time) bool {
	previousSince := PreviousSince(since, now)

	for _, synced := range ranges {
		if !synced.IsCaughtUp || synced.From.After(previousSince) || synced.To.Before(since) {
			return false
		}
	}

	return len(ranges) > 0
}

// PreviousStatsByLogin computes, for each person in current, their stats
// over the window as long as [since, now] that ends at since. prs must
// reach back to PreviousSince.
func PreviousStatsByLogin(
	prs []*model.PullRequest, current []PersonStats, since, now time.Time,
) map[string]PersonStats {
	logins := make([]string, 0, len(current))
	for _, person := range current {
		logins = append(logins, person.Login)
	}

	previous := make(map[string]PersonStats, len(logins))
	for _, person := range ListPersonStats(prs, logins, PreviousSince(since, now), since) {
		previous[person.Login] = person
	}

	return previous
}

// ReviewPair is how many reviews one person gave on another's pull requests.
type ReviewPair struct {
	Reviewer string
	Author   string
	Reviews  int
}

// ReviewCount is how many reviews link a person to someone else.
type ReviewCount struct {
	Login   string
	Reviews int
}

// ListReviewPairs counts the reviews each person gave each author over
// [since, now], most first. Reviews by bots or on one's own pull request
// are left out.
func ListReviewPairs(prs []*model.PullRequest, since, now time.Time) []ReviewPair {
	counts := map[ReviewPair]int{}

	for _, pr := range prs {
		for _, event := range pr.Events {
			if !isReviewBy(event, pr.Author) || event.Actor == "" || IsBot(event.Actor) ||
				!isWithin(event.At, since, now) {
				continue
			}

			counts[ReviewPair{Reviewer: event.Actor, Author: pr.Author}]++
		}
	}

	pairs := make([]ReviewPair, 0, len(counts))
	for pair, reviews := range counts {
		pair.Reviews = reviews
		pairs = append(pairs, pair)
	}

	slices.SortFunc(pairs, func(a, b ReviewPair) int {
		return cmp.Or(cmp.Compare(b.Reviews, a.Reviews), cmp.Compare(a.Reviewer, b.Reviewer),
			cmp.Compare(a.Author, b.Author))
	})

	return pairs
}

// ListReviewersOf lists who reviewed author's pull requests in pairs, most
// reviews first.
func ListReviewersOf(pairs []ReviewPair, author string) []ReviewCount {
	var reviewers []ReviewCount

	for _, pair := range pairs {
		if pair.Author == author {
			reviewers = append(reviewers, ReviewCount{Login: pair.Reviewer, Reviews: pair.Reviews})
		}
	}

	return reviewers
}

// ListAuthorsReviewedBy lists whose pull requests reviewer reviewed in
// pairs, most reviews first.
func ListAuthorsReviewedBy(pairs []ReviewPair, reviewer string) []ReviewCount {
	var authors []ReviewCount

	for _, pair := range pairs {
		if pair.Reviewer == reviewer {
			authors = append(authors, ReviewCount{Login: pair.Author, Reviews: pair.Reviews})
		}
	}

	return authors
}

// OffHoursPercent is the share of login's activity over [since, now] that
// fell on a weekend or outside working hours in loc. It is a burnout
// signal to raise privately, not something to rank people on.
func OffHoursPercent(prs []*model.PullRequest, login string, since, now time.Time, loc *time.Location) int {
	var total, off int

	eachActivity(prs, login, func(at time.Time) {
		if !isWithin(at, since, now) {
			return
		}

		total++

		if isOffHours(at.In(loc)) {
			off++
		}
	})

	return percentOf(off, total)
}

func isOffHours(at time.Time) bool {
	if weekday := at.Weekday(); weekday == time.Saturday || weekday == time.Sunday {
		return true
	}

	return at.Hour() < workdayStartHour || at.Hour() >= workdayEndHour
}
