package web

import (
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/Luckystrike561/teampulse/internal/insight"
)

type syncView struct {
	FinishedAt time.Time
	Error      string
	Synced     int
	IsRunning  bool
}

type pageMeta struct {
	Title  string
	Active string
	Scope  string
	Sync   syncView
}

type todayView struct {
	Now              time.Time
	CheckIns         []insight.CheckIn
	Stuck            []insight.StuckPullRequest
	QuietWorkingDays int
	StuckAfter       time.Duration
}

type teamView struct {
	Now        time.Time
	Stats      []insight.PersonStats
	Medians    insight.TeamMedians
	Sort       insight.Column
	WindowDays int
}

type personView struct {
	Now           time.Time
	Authored      []authoredRow
	AwaitingThem  []insight.StuckPullRequest
	Stats         insight.PersonStats
	Medians       insight.TeamMedians
	WindowDays    int
	QuietWorkDays int
}

func formatDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return "–"
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		days := int(d.Hours()) / 24

		hours := int(d.Hours()) % 24
		if hours == 0 || days >= 10 {
			return fmt.Sprintf("%dd", days)
		}

		return fmt.Sprintf("%dd %dh", days, hours)
	}
}

func formatMedian(m insight.Median) string {
	if !m.IsKnown {
		return "–"
	}

	return formatDuration(m.Value)
}

func formatAgo(now, at time.Time) string {
	if at.IsZero() {
		return "never"
	}

	return formatDuration(now.Sub(at)) + " ago"
}

func lastActiveSentence(v personView) string {
	sentence := "Last active " + formatAgo(v.Now, v.Stats.LastActivity)
	if v.QuietWorkDays > 0 {
		sentence += fmt.Sprintf(" (%d working days)", v.QuietWorkDays)
	}

	return sentence + "."
}

func columnLabel(c insight.Column) string {
	switch c {
	case insight.ColumnMerged:
		return "Merged"
	case insight.ColumnCycle:
		return "Cycle time"
	case insight.ColumnSize:
		return "PR size"
	case insight.ColumnReviews:
		return "Reviews"
	case insight.ColumnReviewResponse:
		return "Review response"
	case insight.ColumnReviewComments:
		return "Review comments"
	case insight.ColumnCommits:
		return "Commits"
	case insight.ColumnActiveDays:
		return "Active days"
	case insight.ColumnLastActivity:
		return "Last activity"
	case insight.ColumnUnspecified:
		return ""
	default:
		return ""
	}
}

func columnHint(c insight.Column) string {
	if c.IsLowerBetter() {
		return "median, lower ranks first"
	}

	return "higher ranks first"
}

func cellOf(s insight.PersonStats, c insight.Column, now time.Time) string {
	switch c {
	case insight.ColumnMerged:
		return strconv.Itoa(s.Merged)
	case insight.ColumnCycle:
		return formatMedian(s.MedianCycle)
	case insight.ColumnSize:
		if s.Opened == 0 {
			return "–"
		}

		return strconv.Itoa(s.MedianSize)
	case insight.ColumnReviews:
		return strconv.Itoa(s.Reviews)
	case insight.ColumnReviewResponse:
		return formatMedian(s.MedianReviewResponse)
	case insight.ColumnReviewComments:
		return strconv.Itoa(s.ReviewComments)
	case insight.ColumnCommits:
		return strconv.Itoa(s.Commits)
	case insight.ColumnActiveDays:
		return strconv.Itoa(s.ActiveDays)
	case insight.ColumnLastActivity:
		return formatAgo(now, s.LastActivity)
	case insight.ColumnUnspecified:
		return ""
	default:
		return ""
	}
}

func teamURL(window int, column insight.Column) string {
	query := url.Values{"window": {strconv.Itoa(window)}, "sort": {column.Key()}}

	return "/team?" + query.Encode()
}

func personURL(login string, window int) string {
	return "/people/" + url.PathEscape(login) + "?window=" + strconv.Itoa(window)
}

// comparison describes a person's value next to the team median.
type comparison struct {
	Label  string
	Person string
	Team   string
	Note   string
}

func durationNote(person, team insight.Median) string {
	if !person.IsKnown || !team.IsKnown || team.Value == 0 {
		return ""
	}

	ratio := float64(person.Value) / float64(team.Value)
	switch {
	case ratio >= 1.5:
		return fmt.Sprintf("%.1f× slower than the team", ratio)
	case ratio <= 0.67:
		return fmt.Sprintf("%.1f× faster than the team", 1/ratio)
	default:
		return "close to the team"
	}
}

func countNote(person, team int, more, fewer string) string {
	switch {
	case team == 0 && person == 0:
		return ""
	case float64(person) >= 1.5*float64(team):
		return more
	case float64(person) <= 0.67*float64(team):
		return fewer
	default:
		return "close to the team"
	}
}

func habitsOf(v personView) []comparison {
	s, m := v.Stats, v.Medians

	size := "–"
	if s.Opened > 0 {
		size = strconv.Itoa(s.MedianSize) + " lines"
	}

	return []comparison{
		{
			Label:  "Cycle time (open → merge)",
			Person: formatMedian(s.MedianCycle),
			Team:   formatMedian(m.Cycle),
			Note:   durationNote(s.MedianCycle, m.Cycle),
		},
		{
			Label:  "Review response (request → review)",
			Person: formatMedian(s.MedianReviewResponse),
			Team:   formatMedian(m.ReviewResponse),
			Note:   durationNote(s.MedianReviewResponse, m.ReviewResponse),
		},
		{
			Label:  "PR size",
			Person: size,
			Team:   strconv.Itoa(m.Size) + " lines",
			Note:   countNote(s.MedianSize, m.Size, "larger PRs than the team", "smaller PRs than the team"),
		},
		{
			Label:  "Opened as draft",
			Person: strconv.Itoa(s.DraftPercent) + "%",
			Team:   strconv.Itoa(m.DraftPercent) + "%",
		},
		{
			Label:  "Reviews given",
			Person: strconv.Itoa(s.Reviews),
			Team:   strconv.Itoa(m.Reviews),
			Note:   countNote(s.Reviews, m.Reviews, "reviews more than the team", "reviews less than the team"),
		},
		{
			Label:  "Active days",
			Person: strconv.Itoa(s.ActiveDays),
			Team:   strconv.Itoa(m.ActiveDays),
			Note:   countNote(s.ActiveDays, m.ActiveDays, "more active days than the team", "fewer active days than the team"),
		},
	}
}

func blockerClass(kind insight.BlockerKind) string {
	switch kind {
	case insight.BlockerKindChecksFailing:
		return "badge bad"
	case insight.BlockerKindAwaitingReview, insight.BlockerKindNoReviewer:
		return "badge warn"
	case insight.BlockerKindAwaitingAuthor, insight.BlockerKindAwaitingMerge:
		return "badge info"
	case insight.BlockerKindDraft, insight.BlockerKindUnspecified:
		return "badge"
	default:
		return "badge"
	}
}
