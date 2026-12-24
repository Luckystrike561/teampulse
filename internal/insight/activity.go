// Package insight turns stored pull requests into check-ins, rankings and trends.
package insight

import (
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

const (
	hoursPerDay = 24
	daysPerWeek = 7
	// dailyBucketsUpToDays is the longest window still cut into one bucket
	// per day. Longer windows get a bucket per week.
	dailyBucketsUpToDays = 31
)

// BucketDaysFor is how many days each bucket of a windowDays long
// timeline spans.
func BucketDaysFor(windowDays int) int {
	if windowDays > dailyBucketsUpToDays {
		return daysPerWeek
	}

	return 1
}

// Timeline cuts [Since, Now] into buckets of Days calendar days in
// Location, the first starting at midnight on the day of Since. Days must
// be at least 1.
type Timeline struct {
	Since    time.Time
	Now      time.Time
	Location *time.Location
	Days     int
}

func (t Timeline) indexOf(at time.Time) int {
	elapsed := calendarDayOf(at.In(t.Location)).Sub(calendarDayOf(t.Since.In(t.Location)))

	return int(elapsed/(hoursPerDay*time.Hour)) / t.Days
}

// calendarDayOf is at's date as midnight UTC, so whole days between two
// dates divide evenly even across a daylight saving change.
func calendarDayOf(at time.Time) time.Time {
	year, month, day := at.Date()

	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func (t Timeline) indexWithin(at time.Time) (int, bool) {
	if !isWithin(at, t.Since, t.Now) {
		return 0, false
	}

	return t.indexOf(at), true
}

func (t Timeline) starts() []time.Time {
	year, month, day := t.Since.In(t.Location).Date()

	starts := make([]time.Time, max(t.indexOf(t.Now)+1, 0))
	for i := range starts {
		starts[i] = time.Date(year, month, day+i*t.Days, 0, 0, 0, 0, t.Location)
	}

	return starts
}

// Bucket is what happened over one stretch of a timeline.
type Bucket struct {
	Start time.Time
	// MedianCycle runs from creation to merge over the pull requests
	// merged in the bucket.
	MedianCycle Median
	Opened      int
	Merged      int
	// Closed counts pull requests closed without merge.
	Closed int
	// Reviews counts reviews on someone else's pull request.
	Reviews int
	// Actions counts everything done: opening pull requests and every
	// timeline event, from commits to reviews.
	Actions int
}

// ListBuckets counts, per bucket of timeline, the pull requests login
// opened, merged and closed, the reviews they gave and all their actions.
// An empty login counts everyone, bots left out of reviews and actions.
func ListBuckets(prs []*model.PullRequest, login string, timeline Timeline) []Bucket {
	starts := timeline.starts()
	buckets := make([]Bucket, len(starts))
	cycles := make([][]time.Duration, len(starts))

	for i, start := range starts {
		buckets[i].Start = start
	}

	for _, pr := range prs {
		if login == "" || pr.Author == login {
			countAuthored(buckets, cycles, pr, timeline)
		}

		countReviews(buckets, pr, login, timeline)
	}

	eachActivity(prs, login, func(at time.Time) {
		if i, ok := timeline.indexWithin(at); ok {
			buckets[i].Actions++
		}
	})

	for i := range buckets {
		buckets[i].MedianCycle = medianOf(cycles[i])
	}

	return buckets
}

// ListBucketsByRepo is ListBuckets for everyone, per repository of prs.
func ListBucketsByRepo(prs []*model.PullRequest, timeline Timeline) map[string][]Bucket {
	groups := groupByRepo(prs)

	buckets := make(map[string][]Bucket, len(groups))
	for repo, repoPRs := range groups {
		buckets[repo] = ListBuckets(repoPRs, "", timeline)
	}

	return buckets
}

func countAuthored(buckets []Bucket, cycles [][]time.Duration, pr *model.PullRequest, timeline Timeline) {
	if i, ok := timeline.indexWithin(pr.CreatedAt); ok {
		buckets[i].Opened++
	}

	if i, ok := timeline.indexWithin(pr.MergedAt); ok {
		buckets[i].Merged++
		cycles[i] = append(cycles[i], pr.MergedAt.Sub(pr.CreatedAt))
	}

	if pr.State != model.PullRequestStateClosed {
		return
	}

	if i, ok := timeline.indexWithin(pr.ClosedAt); ok {
		buckets[i].Closed++
	}
}

func countReviews(buckets []Bucket, pr *model.PullRequest, login string, timeline Timeline) {
	for _, event := range pr.Events {
		if !isReviewBy(event, pr.Author) || !isTracked(event.Actor, login) {
			continue
		}

		if i, ok := timeline.indexWithin(event.At); ok {
			buckets[i].Reviews++
		}
	}
}

// isTracked reports whether actor's activity counts for login: their own,
// or anyone's but a bot's when login is empty.
func isTracked(actor, login string) bool {
	if login == "" {
		return actor != "" && !IsBot(actor)
	}

	return actor == login
}

// eachActivity calls visit with the time of everything login did in prs:
// opening a pull request and every timeline event they are the actor of.
func eachActivity(prs []*model.PullRequest, login string, visit func(time.Time)) {
	for _, pr := range prs {
		if isTracked(pr.Author, login) {
			visit(pr.CreatedAt)
		}

		for _, event := range pr.Events {
			if isTracked(event.Actor, login) {
				visit(event.At)
			}
		}
	}
}

// Heatmap counts actions by weekday, Monday first, and hour of the day.
type Heatmap [daysPerWeek][hoursPerDay]int

// HeatmapOf counts login's actions over [since, now] by weekday and hour
// in loc. An empty login counts everyone's, bots left out.
func HeatmapOf(prs []*model.PullRequest, login string, since, now time.Time, loc *time.Location) Heatmap {
	var heatmap Heatmap

	eachActivity(prs, login, func(at time.Time) {
		if !isWithin(at, since, now) {
			return
		}

		local := at.In(loc)
		heatmap[(int(local.Weekday())+daysPerWeek-1)%daysPerWeek][local.Hour()]++
	})

	return heatmap
}
