package insight

import (
	"cmp"
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// openAgeBounds split open pull requests by age: a day, three days, a
// week, two weeks and a month.
var openAgeBounds = []time.Duration{
	hoursPerDay * time.Hour,
	3 * hoursPerDay * time.Hour,
	daysPerWeek * hoursPerDay * time.Hour,
	2 * daysPerWeek * hoursPerDay * time.Hour,
	30 * hoursPerDay * time.Hour,
}

// BlockerCount is how many open pull requests wait on one kind of blocker.
type BlockerCount struct {
	Kind         BlockerKind
	PullRequests int
}

// ListBlockerCounts counts the open pull requests of prs per blocker, most
// first, leaving out the kinds nothing waits on.
func ListBlockerCounts(prs []*model.PullRequest) []BlockerCount {
	counts := map[BlockerKind]int{}

	for _, pr := range prs {
		if pr.IsOpen() {
			counts[BlockerOf(pr).Kind]++
		}
	}

	blockers := make([]BlockerCount, 0, len(counts))
	for kind, count := range counts {
		blockers = append(blockers, BlockerCount{Kind: kind, PullRequests: count})
	}

	slices.SortFunc(blockers, func(a, b BlockerCount) int {
		return cmp.Or(cmp.Compare(b.PullRequests, a.PullRequests), cmp.Compare(a.Kind, b.Kind))
	})

	return blockers
}

// AgeBucket counts the open pull requests opened at least Min and less
// than Max ago. Max is zero on the oldest bucket, which has no upper bound.
type AgeBucket struct {
	Min          time.Duration
	Max          time.Duration
	PullRequests int
}

// ListOpenAges counts the open pull requests of prs by how long ago they
// were opened, youngest first, empty buckets kept.
func ListOpenAges(prs []*model.PullRequest, now time.Time) []AgeBucket {
	buckets := make([]AgeBucket, len(openAgeBounds)+1)

	lower := time.Duration(0)
	for i, upper := range openAgeBounds {
		buckets[i] = AgeBucket{Min: lower, Max: upper}
		lower = upper
	}

	buckets[len(openAgeBounds)].Min = lower

	for _, pr := range prs {
		if !pr.IsOpen() {
			continue
		}

		age := now.Sub(pr.CreatedAt)

		i := 0
		for i < len(openAgeBounds) && age >= openAgeBounds[i] {
			i++
		}

		buckets[i].PullRequests++
	}

	return buckets
}
