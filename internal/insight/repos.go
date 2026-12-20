package insight

import (
	"cmp"
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// Contribution is how many things one person did in a repository: pull
// requests opened, reviews, comments and commits.
type Contribution struct {
	Login   string
	Actions int
}

// RepoStats is what happened in one repository over a time window, and
// what is open there now.
type RepoStats struct {
	LastActivity time.Time
	Repo         string
	MedianCycle  Median
	// Contributors are ordered by most actions first, bots left out.
	Contributors []Contribution
	Open         int
	Merged       int
	// Stuck counts the stuck pull requests as CountStuck does.
	Stuck int
	// BusFactor is the fewest contributors whose actions add up to half of
	// the repository's or more: how few people leaving would stall it.
	BusFactor int
}

// ListRepoStats computes the stats of every repository with a pull
// request in prs, most recently active first.
func ListRepoStats(prs []*model.PullRequest, since, now time.Time, stuckAfter time.Duration) []RepoStats {
	groups := groupByRepo(prs)

	stats := make([]RepoStats, 0, len(groups))
	for repo, repoPRs := range groups {
		stats = append(stats, repoStats(repo, repoPRs, since, now, stuckAfter))
	}

	slices.SortFunc(stats, func(a, b RepoStats) int {
		if order := b.LastActivity.Compare(a.LastActivity); order != 0 {
			return order
		}

		return cmp.Compare(a.Repo, b.Repo)
	})

	return stats
}

// ListRepos lists the repositories of prs in alphabetical order.
func ListRepos(prs []*model.PullRequest) []string {
	groups := groupByRepo(prs)

	repos := make([]string, 0, len(groups))
	for repo := range groups {
		repos = append(repos, repo)
	}

	slices.Sort(repos)

	return repos
}

func groupByRepo(prs []*model.PullRequest) map[string][]*model.PullRequest {
	groups := map[string][]*model.PullRequest{}
	for _, pr := range prs {
		groups[pr.Repo] = append(groups[pr.Repo], pr)
	}

	return groups
}

func repoStats(repo string, prs []*model.PullRequest, since, now time.Time, stuckAfter time.Duration) RepoStats {
	stats := RepoStats{Repo: repo, Stuck: CountStuck(ListStuck(prs, now, stuckAfter))}
	actions := map[string]int{}

	var cycles []time.Duration

	record := func(login string, at time.Time) {
		if !isWithin(at, since, now) {
			return
		}

		if at.After(stats.LastActivity) {
			stats.LastActivity = at
		}

		if login != "" && !IsBot(login) {
			actions[login]++
		}
	}

	for _, pr := range prs {
		if pr.IsOpen() {
			stats.Open++
		}

		if !pr.MergedAt.IsZero() && isWithin(pr.MergedAt, since, now) {
			cycles = append(cycles, pr.MergedAt.Sub(pr.CreatedAt))
			stats.Merged++
		}

		record(pr.Author, pr.CreatedAt)

		for _, event := range pr.Events {
			if event.Kind != model.EventKindReviewRequested {
				record(event.Actor, event.At)
			}
		}
	}

	stats.MedianCycle = medianOf(cycles)
	stats.Contributors = rankContributions(actions)
	stats.BusFactor = busFactorOf(stats.Contributors)

	return stats
}

// busFactorOf expects contributions ordered by most actions first.
func busFactorOf(contributions []Contribution) int {
	total := 0
	for _, contribution := range contributions {
		total += contribution.Actions
	}

	covered := 0
	for i, contribution := range contributions {
		covered += contribution.Actions
		if covered*2 >= total {
			return i + 1
		}
	}

	return 0
}

func rankContributions(actions map[string]int) []Contribution {
	contributions := make([]Contribution, 0, len(actions))
	for login, count := range actions {
		contributions = append(contributions, Contribution{Login: login, Actions: count})
	}

	slices.SortFunc(contributions, func(a, b Contribution) int {
		if order := cmp.Compare(b.Actions, a.Actions); order != 0 {
			return order
		}

		return cmp.Compare(a.Login, b.Login)
	})

	return contributions
}

// Overview counts what is in flight across prs now and what landed over
// [since, now].
type Overview struct {
	// MedianCycle runs from creation to merge, and MedianFirstReviewWait
	// from asking for review to the first review, over the pull requests
	// merged in the window.
	MedianCycle           Median
	MedianFirstReviewWait Median
	Open                  int
	AwaitingReview        int
	Merged                int
	// Closed counts pull requests closed without merge in the window.
	Closed int
	// Reviews counts reviews on someone else's pull request in the window,
	// bots left out.
	Reviews      int
	Contributors int
}

// OverviewOf summarizes prs, counting as contributors the people in stats
// with at least one active day.
func OverviewOf(prs []*model.PullRequest, stats []PersonStats, since, now time.Time) Overview {
	var (
		overview         Overview
		cycles           []time.Duration
		firstReviewWaits []time.Duration
	)

	for _, pr := range prs {
		countInFlight(&overview, pr)

		if !pr.MergedAt.IsZero() && isWithin(pr.MergedAt, since, now) {
			overview.Merged++

			phases := PhasesOf(pr, now)
			cycles = append(cycles, phases.Cycle)

			if phases.HasFirstReview {
				firstReviewWaits = append(firstReviewWaits, phases.FirstReviewWait)
			}
		}

		if pr.State == model.PullRequestStateClosed && isWithin(pr.ClosedAt, since, now) {
			overview.Closed++
		}

		overview.Reviews += countReviewsWithin(pr, since, now)
	}

	overview.MedianCycle = medianOf(cycles)
	overview.MedianFirstReviewWait = medianOf(firstReviewWaits)

	for _, person := range stats {
		if person.ActiveDays > 0 {
			overview.Contributors++
		}
	}

	return overview
}

func countInFlight(overview *Overview, pr *model.PullRequest) {
	if !pr.IsOpen() {
		return
	}

	overview.Open++

	if BlockerOf(pr).Kind == BlockerKindAwaitingReview {
		overview.AwaitingReview++
	}
}

func countReviewsWithin(pr *model.PullRequest, since, now time.Time) int {
	reviews := 0

	for _, event := range pr.Events {
		if isReviewBy(event, pr.Author) && isTracked(event.Actor, "") && isWithin(event.At, since, now) {
			reviews++
		}
	}

	return reviews
}
