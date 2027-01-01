package web

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/Luckystrike561/teampulse/internal/insight"
	"github.com/Luckystrike561/teampulse/internal/model"
)

const (
	avatarSmall  = 28
	avatarMedium = 36
	avatarLarge  = 72
	// stackedAvatars is how many contributors a repository card shows
	// before summing up the rest.
	stackedAvatars = 8
	// shownReviewPairs is how many reviewer and author pairs the
	// contributors page lists.
	shownReviewPairs = 12
	// minApprovalsForNote keeps the silent approval note from firing on a
	// sample too small to mean anything.
	minApprovalsForNote = 3
	// offHoursWarnPercent is the share of weekend or late activity worth a
	// private conversation.
	offHoursWarnPercent = 30
	notEnoughHistory    = "not enough history to compare"
)

type syncView struct {
	FinishedAt  time.Time
	PausedUntil time.Time
	Error       string
	Synced      int
	IsRunning   bool
}

// filter narrows a page to one repository, every repository when Repo is
// empty, and to the last WindowDays days.
type filter struct {
	Repo       string
	WindowDays int
}

func (f filter) url(path string, query url.Values) string {
	if query == nil {
		query = url.Values{}
	}

	if f.Repo != "" {
		query.Set("repo", f.Repo)
	}

	if f.WindowDays != 0 && f.WindowDays != defaultWindowDays {
		query.Set("window", strconv.Itoa(f.WindowDays))
	}

	if len(query) == 0 {
		return path
	}

	return path + "?" + query.Encode()
}

type pageMeta struct {
	Title  string
	Active string
	// Path is where the repository picker sends its choice.
	Path   string
	Sort   string
	Repos  []string
	Filter filter
	Sync   syncView
	// HasRepoPicker is false on pages that already list every repository.
	HasRepoPicker bool
	Assets        *staticAssets
}

type windowLink struct {
	URL      string
	Days     int
	IsActive bool
}

func windowLinks(current filter, urlOf func(filter) string) []windowLink {
	links := make([]windowLink, 0, len(windowDays))
	for _, days := range windowDays {
		links = append(links, windowLink{
			URL:      urlOf(filter{Repo: current.Repo, WindowDays: days}),
			Days:     days,
			IsActive: days == current.WindowDays,
		})
	}

	return links
}

type todayView struct {
	Now      time.Time
	Filter   filter
	CheckIns []insight.CheckIn
	Stuck    []insight.StuckPullRequest
	Overview insight.Overview
	// Previous is the overview of the window before, for trends. Nil without
	// enough history.
	Previous         *insight.Overview
	Throughput       []insight.Bucket
	CycleTrend       []insight.Bucket
	Blockers         []insight.BlockerCount
	OpenAges         []insight.AgeBucket
	QuietWorkingDays int
	StuckAfter       time.Duration
	// StuckCount counts Stuck as insight.CountStuck does, so it can be lower
	// than the rows Stuck lists.
	StuckCount int
	RepoCount  int
	BucketDays int
}

type contributorsView struct {
	Now      time.Time
	Filter   filter
	TimeZone string
	Stats    []insight.PersonStats
	// Previous holds each person's stats over the window before this one. Nil
	// without enough history.
	Previous    map[string]insight.PersonStats
	ReviewPairs []insight.ReviewPair
	Medians     insight.Medians
	Heatmap     insight.Heatmap
	Sort        insight.Column
}

type reposView struct {
	Now    time.Time
	Filter filter
	Repos  []insight.RepoStats
	// Activity holds each repository's buckets over the window.
	Activity   map[string][]insight.Bucket
	BucketDays int
}

type personView struct {
	Now          time.Time
	Filter       filter
	TimeZone     string
	Authored     []insight.AuthoredPullRequest
	AwaitingThem []insight.StuckPullRequest
	ReviewedBy   []insight.ReviewCount
	ReviewsFor   []insight.ReviewCount
	Activity     []insight.Bucket
	Stats        insight.PersonStats
	// Previous is their stats over the window before. Nil without enough
	// history.
	Previous        *insight.PersonStats
	Medians         insight.Medians
	Heatmap         insight.Heatmap
	QuietWorkDays   int
	OffHoursPercent int
	BucketDays      int
}

func todayURL(f filter) string {
	return filter{Repo: f.Repo}.url("/", nil)
}

func contributorsURL(f filter, column insight.Column) string {
	query := url.Values{}
	if column != insight.ColumnUnspecified && column != defaultColumn {
		query.Set("sort", column.Key())
	}

	return f.url("/contributors", query)
}

func reposURL(f filter) string {
	return filter{WindowDays: f.WindowDays}.url("/repos", nil)
}

func personURL(login string, f filter) string {
	return f.url("/people/"+url.PathEscape(login), nil)
}

func githubURL(path string) templ.SafeURL {
	return templ.SafeURL("https://github.com/" + path)
}

func scopeSentence(f filter, everywhere string) string {
	if f.Repo == "" {
		return everywhere
	}

	return "in " + f.Repo
}

func windowSentence(days int) string {
	return "last " + strconv.Itoa(days) + " days"
}

// windowTrendHint names the window and how count changed since the window
// before it.
func windowTrendHint(v todayView, count func(insight.Overview) int) string {
	window := windowSentence(v.Filter.WindowDays)
	if v.Previous == nil {
		return window + ", " + notEnoughHistory
	}

	delta := deltaNote(count(v.Overview), count(*v.Previous))
	if delta.Text == "" {
		return window
	}

	return window + ", " + delta.Text
}

func contributorsSentence(v contributorsView) string {
	sentence := "Everyone who opened, reviewed, commented or pushed " +
		scopeSentence(v.Filter, "across all repositories") + ", " + windowSentence(v.Filter.WindowDays) + "."
	if v.Previous == nil {
		sentence += " Not enough history to compare with the window before."
	}

	return sentence
}

func noActivitySentence(f filter) string {
	where := ""
	if f.Repo != "" {
		where = " in " + f.Repo
	}

	return "No activity" + where + " in the " + windowSentence(f.WindowDays) + "."
}

func sortArrow(c insight.Column) string {
	if c.IsLowerBetter() {
		return "↑"
	}

	return "↓"
}

func countNoun(count int, singular, plural string) string {
	if count == 1 {
		return "1 " + singular
	}

	return strconv.Itoa(count) + " " + plural
}

func repoActivitySentence(repo insight.RepoStats, now time.Time) string {
	if repo.LastActivity.IsZero() {
		return "no activity in this window"
	}

	contributors := countNoun(len(repo.Contributors), "contributor", "contributors")

	return contributors + " · active " + formatAgo(now, repo.LastActivity)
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

func avatarURL(login string, size int) string {
	return "https://github.com/" + url.PathEscape(login) + ".png?size=" + strconv.Itoa(size*2)
}

func initialsOf(login string) string {
	name := strings.TrimSuffix(login, "[bot]")
	if len(name) > 2 {
		name = name[:2]
	}

	return strings.ToUpper(name)
}

func avatarStyle(size int) templ.SafeCSS {
	return templ.SafeCSS(fmt.Sprintf("width:%dpx;height:%dpx", size, size))
}

func repoOwnerOf(repo string) string {
	owner, _, _ := strings.Cut(repo, "/")

	return owner + "/"
}

func repoNameOf(repo string) string {
	_, name, found := strings.Cut(repo, "/")
	if !found {
		return repo
	}

	return name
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
	case insight.ColumnAuthorResponse:
		return "Author response"
	case insight.ColumnMergedWithoutChanges:
		return "No rework"
	case insight.ColumnUnspecified:
		return ""
	default:
		return ""
	}
}

const (
	openPullRequestsDescription = "Pull requests they authored that are open now, whatever the window."
	reviewRequestsDescription   = "Open pull requests waiting on their review now, whatever the window."
)

func columnHint(c insight.Column) string {
	if c.IsLowerBetter() {
		return "Ranks lower first. Click to sort."
	}

	return "Ranks higher first. Click to sort."
}

// columnDescription says what a ranking column measures.
func columnDescription(c insight.Column) string {
	switch c {
	case insight.ColumnMerged:
		return "Pull requests they authored that were merged in the window."
	case insight.ColumnMergedWithoutChanges:
		return "Share of their merged pull requests that no review asked to change."
	case insight.ColumnCycle:
		return "Median time from opening a pull request to merging it, over their pull requests merged in the window."
	case insight.ColumnSize:
		return "Median lines added plus deleted in the pull requests they opened."
	case insight.ColumnAuthorResponse:
		return "Median time they took to answer a change request with a commit or comment, " +
			"over their merged pull requests that had one."
	case insight.ColumnReviews:
		return "Reviews they submitted: approvals, change requests and comments. " +
			"GitHub records a reply in a review thread as a review too."
	case insight.ColumnReviewResponse:
		return "Median time from being asked for a review to submitting it."
	case insight.ColumnReviewComments:
		return "Comments they left inside reviews and on diff lines."
	case insight.ColumnCommits:
		return "Commits they authored on pull requests. Commits pushed straight to a branch are not seen."
	case insight.ColumnActiveDays:
		return "Days with at least one pull request opened, review, comment or commit."
	case insight.ColumnLastActivity:
		return "When they last opened, reviewed, commented on or pushed to a pull request."
	case insight.ColumnUnspecified:
		return ""
	default:
		return ""
	}
}

func cellOf(s insight.PersonStats, c insight.Column, now time.Time) string {
	if count, ok := countOf(s, c); ok {
		return strconv.Itoa(count)
	}

	switch c {
	case insight.ColumnCycle:
		return formatMedian(s.MedianCycle)
	case insight.ColumnSize:
		if s.Opened == 0 {
			return "–"
		}

		return strconv.Itoa(s.MedianSize)
	case insight.ColumnReviewResponse:
		return formatMedian(s.MedianReviewResponse)
	case insight.ColumnLastActivity:
		return formatAgo(now, s.LastActivity)
	case insight.ColumnAuthorResponse:
		return formatMedian(s.MedianAuthorResponse)
	case insight.ColumnMergedWithoutChanges:
		return percentOfMerged(s)
	default:
		return ""
	}
}

// countOf reports the value of the columns that count things, which are
// the ones drawn with a bar.
func countOf(s insight.PersonStats, c insight.Column) (int, bool) {
	switch c {
	case insight.ColumnMerged:
		return s.Merged, true
	case insight.ColumnReviews:
		return s.Reviews, true
	case insight.ColumnReviewComments:
		return s.ReviewComments, true
	case insight.ColumnCommits:
		return s.Commits, true
	case insight.ColumnActiveDays:
		return s.ActiveDays, true
	default:
		return 0, false
	}
}

// barWidth is a person's count on column as a share of the highest count,
// empty for columns that do not count things.
func barWidth(stats []insight.PersonStats, person insight.PersonStats, column insight.Column) templ.SafeCSS {
	count, ok := countOf(person, column)
	if !ok {
		return ""
	}

	highest := 0

	for _, other := range stats {
		value, _ := countOf(other, column)
		highest = max(highest, value)
	}

	if highest == 0 {
		return ""
	}

	return percentWidth(count, highest)
}

// tone colours a value: good, bad, warn or neutral when empty.
type tone string

const (
	toneNeutral tone = ""
	toneGood    tone = "good"
	toneBad     tone = "bad"
	toneWarn    tone = "warn"
	toneInfo    tone = "info"
)

func toneIf(isRaised bool, raised tone) tone {
	if isRaised {
		return raised
	}

	return toneNeutral
}

type note struct {
	Text string
	Tone tone
}

// comparison describes a person's value next to everyone's median.
type comparison struct {
	Label  string
	Person string
	Median string
	Note   note
}

func durationNote(person, median insight.Median) note {
	if !person.IsKnown || !median.IsKnown || median.Value == 0 {
		return note{}
	}

	ratio := float64(person.Value) / float64(median.Value)
	switch {
	case ratio >= 1.5:
		return note{Text: fmt.Sprintf("%.1f× slower than the median", ratio), Tone: toneBad}
	case ratio <= 0.67:
		return note{Text: fmt.Sprintf("%.1f× faster than the median", 1/ratio), Tone: toneGood}
	default:
		return note{Text: "close to the median"}
	}
}

// waitNote compares how long others leave a person's pull requests
// waiting, which says more about the team than about them.
func waitNote(person, median insight.Median) note {
	comparison := durationNote(person, median)

	switch comparison.Tone {
	case toneBad:
		return note{Text: "their PRs wait longer than most, nudge reviewers", Tone: toneWarn}
	case toneGood:
		return note{Text: "their PRs get reviewed sooner than most", Tone: toneGood}
	case toneNeutral, toneWarn:
		return comparison
	default:
		return comparison
	}
}

func countNote(person, median int, more, fewer note) note {
	switch {
	case median == 0 && person == 0:
		return note{}
	case float64(person) >= 1.5*float64(median):
		return more
	case float64(person) <= 0.67*float64(median):
		return fewer
	default:
		return note{Text: "close to the median"}
	}
}

// habitGroup is a titled set of rows of the habits table.
type habitGroup struct {
	Title string
	Rows  []comparison
}

func habitGroupsOf(v personView) []habitGroup {
	return []habitGroup{
		{Title: "Delivery speed", Rows: speedHabits(v.Stats, v.Medians)},
		{Title: "Quality", Rows: qualityHabits(v.Stats, v.Medians)},
		{Title: "Reviews", Rows: reviewHabits(v.Stats, v.Medians)},
		{Title: "Workload", Rows: workloadHabits(v)},
	}
}

func speedHabits(s insight.PersonStats, m insight.Medians) []comparison {
	return []comparison{
		{
			Label:  "Cycle time (open → merge)",
			Person: formatMedian(s.MedianCycle),
			Median: formatMedian(m.Cycle),
			Note:   durationNote(s.MedianCycle, m.Cycle),
		},
		{
			Label:  "Slowest 10% of merges",
			Person: formatMedian(s.P90Cycle),
			Median: formatMedian(m.P90Cycle),
			Note:   durationNote(s.P90Cycle, m.P90Cycle),
		},
		{
			Label:  "Wait for a first review on their PRs",
			Person: formatMedian(s.MedianFirstReviewWait),
			Median: formatMedian(m.FirstReviewWait),
			Note:   waitNote(s.MedianFirstReviewWait, m.FirstReviewWait),
		},
		{
			Label:  "Author response (changes requested → answer)",
			Person: formatMedian(s.MedianAuthorResponse),
			Median: formatMedian(m.AuthorResponse),
			Note:   durationNote(s.MedianAuthorResponse, m.AuthorResponse),
		},
	}
}

func qualityHabits(s insight.PersonStats, m insight.Medians) []comparison {
	size, large := "–", "–"
	if s.Opened > 0 {
		size = strconv.Itoa(s.MedianSize) + " lines"
		large = strconv.Itoa(s.LargePercent) + "%"
	}

	return []comparison{
		{
			Label:  "PR size",
			Person: size,
			Median: strconv.Itoa(m.Size) + " lines",
			Note: countNote(s.MedianSize, m.Size,
				note{Text: "larger PRs than the median", Tone: toneWarn},
				note{Text: "smaller PRs than the median", Tone: toneGood}),
		},
		{
			Label:  "Large PRs (over " + strconv.Itoa(insight.LargePullRequestLines) + " lines)",
			Person: large,
			Median: strconv.Itoa(m.LargePercent) + "%",
			Note: countNote(s.LargePercent, m.LargePercent,
				note{Text: "more large PRs than the median", Tone: toneWarn},
				note{Text: "fewer large PRs than the median", Tone: toneGood}),
		},
		{
			Label:  "Merged without change requests",
			Person: percentOfMerged(s),
			Median: strconv.Itoa(m.MergedWithoutChangesPercent) + "%",
			Note: countNote(s.MergedWithoutChangesPercent, m.MergedWithoutChangesPercent,
				note{Text: "less rework than the median", Tone: toneGood},
				note{Text: "more rework than the median", Tone: toneWarn}),
		},
		{
			Label:  "Opened as draft",
			Person: strconv.Itoa(s.DraftPercent) + "%",
			Median: strconv.Itoa(m.DraftPercent) + "%",
		},
		{
			Label:  "Closed without merge",
			Person: strconv.Itoa(s.Abandoned),
			Median: "–",
			Note:   noteIf(s.Abandoned > 0, note{Text: "ask what stopped them", Tone: toneWarn}),
		},
	}
}

func reviewHabits(s insight.PersonStats, m insight.Medians) []comparison {
	return []comparison{
		{
			Label:  "Reviews given",
			Person: strconv.Itoa(s.Reviews),
			Median: strconv.Itoa(m.Reviews),
			Note: countNote(s.Reviews, m.Reviews,
				note{Text: "reviews more than the median", Tone: toneGood},
				note{Text: "reviews less than the median", Tone: toneBad}),
		},
		{
			Label:  "Reviews received on their PRs",
			Person: strconv.Itoa(s.ReviewsReceived),
			Median: strconv.Itoa(m.ReviewsReceived),
			Note: countNote(s.ReviewsReceived, m.ReviewsReceived,
				note{Text: "gets more reviews than the median"},
				note{Text: "gets fewer reviews than the median", Tone: toneWarn}),
		},
		{
			Label:  "Review response (request → review)",
			Person: formatMedian(s.MedianReviewResponse),
			Median: formatMedian(m.ReviewResponse),
			Note:   durationNote(s.MedianReviewResponse, m.ReviewResponse),
		},
		{
			Label:  "Approvals without any comment",
			Person: strconv.Itoa(s.SilentApprovals) + " of " + strconv.Itoa(s.Approvals),
			Median: "–",
			Note: noteIf(s.Approvals >= minApprovalsForNote && s.SilentApprovals*2 > s.Approvals,
				note{Text: "most approvals leave no comment", Tone: toneWarn}),
		},
		{
			Label:  "Changes requested on others' PRs",
			Person: strconv.Itoa(s.ChangesRequested),
			Median: "–",
		},
		{
			Label:  "Review requests waiting on them",
			Person: formatDuration(s.PendingReviewWait),
			Median: "–",
			Note: noteIf(s.PendingReviews > 0,
				note{Text: "summed over " + countNoun(s.PendingReviews, "open PR", "open PRs"), Tone: toneWarn}),
		},
	}
}

func workloadHabits(v personView) []comparison {
	s, m := v.Stats, v.Medians

	return []comparison{
		{
			Label:  "Active days",
			Person: strconv.Itoa(s.ActiveDays),
			Median: strconv.Itoa(m.ActiveDays),
			Note: countNote(s.ActiveDays, m.ActiveDays,
				note{Text: "more active days than the median", Tone: toneGood},
				note{Text: "fewer active days than the median", Tone: toneBad}),
		},
		{
			Label:  "Repositories touched",
			Person: strconv.Itoa(s.Repos),
			Median: "–",
		},
		{
			Label:  "Weekend or outside 8:00 to 20:00 (" + v.TimeZone + ")",
			Person: strconv.Itoa(v.OffHoursPercent) + "%",
			Median: "–",
			Note: noteIf(v.OffHoursPercent >= offHoursWarnPercent,
				note{Text: "a lot of off-hours work, check in privately", Tone: toneWarn}),
		},
	}
}

func noteIf(isShown bool, shown note) note {
	if isShown {
		return shown
	}

	return note{}
}

func percentOfMerged(s insight.PersonStats) string {
	if s.Merged == 0 {
		return "–"
	}

	return strconv.Itoa(s.MergedWithoutChangesPercent) + "%"
}

// deltaNote is the change from previous to current, good when it grew.
func deltaNote(current, previous int) note {
	switch {
	case current > previous:
		return note{Text: "+" + strconv.Itoa(current-previous), Tone: toneGood}
	case current < previous:
		return note{Text: "−" + strconv.Itoa(previous-current), Tone: toneBad}
	default:
		return note{}
	}
}

// columnDelta is the change of a count column since the previous window,
// empty for columns that do not count things and without enough history.
func columnDelta(v contributorsView, person insight.PersonStats, column insight.Column) note {
	previous, hasPrevious := v.Previous[person.Login]

	count, isCount := countOf(person, column)
	if !hasPrevious || !isCount {
		return note{}
	}

	before, _ := countOf(previous, column)

	return deltaNote(count, before)
}

func trendHint(v personView, count func(insight.PersonStats) int) string {
	if v.Previous == nil {
		return notEnoughHistory
	}

	delta := deltaNote(count(v.Stats), count(*v.Previous))
	if delta.Text == "" {
		return "same as the window before"
	}

	return delta.Text + " vs the window before"
}

func pendingWaitSentence(s insight.PersonStats) string {
	if s.PendingReviewWait <= 0 {
		return ""
	}

	return formatDuration(s.PendingReviewWait) + " of waiting in total."
}

func topReviewPairs(pairs []insight.ReviewPair) []insight.ReviewPair {
	return pairs[:min(len(pairs), shownReviewPairs)]
}

// busFactorTone flags a repository one person carries, unless they are
// its only contributor anyway.
func busFactorTone(repo insight.RepoStats) tone {
	return toneIf(repo.BusFactor == 1 && len(repo.Contributors) > 1, toneBad)
}

const badgeClass = "badge"

func blockerClass(kind insight.BlockerKind) string {
	if kindTone := blockerTone(kind); kindTone != toneNeutral {
		return badgeClass + " " + string(kindTone)
	}

	return badgeClass
}

func blockerTone(kind insight.BlockerKind) tone {
	switch kind {
	case insight.BlockerKindChecksFailing:
		return toneBad
	case insight.BlockerKindAwaitingReview, insight.BlockerKindNoReviewer:
		return toneWarn
	case insight.BlockerKindAwaitingAuthor, insight.BlockerKindAwaitingMerge:
		return toneInfo
	case insight.BlockerKindDraft, insight.BlockerKindUnspecified:
		return toneNeutral
	default:
		return toneNeutral
	}
}

func stateClass(state model.PullRequestState) string {
	if state == model.PullRequestStateMerged {
		return badgeClass + " merged"
	}

	return badgeClass
}

type phaseSegment struct {
	Class string
	Width templ.SafeCSS
}

// phaseSegmentsOf draws a pull request's phases as shares of its life.
// Phases can overlap, so the bar is scaled to whichever is longer: the
// whole life or the sum of the phases.
func phaseSegmentsOf(p insight.Phases) []phaseSegment {
	spans := []struct {
		class    string
		duration time.Duration
	}{
		{"phase-draft", p.Draft},
		{"phase-review", p.FirstReviewWait},
		{"phase-author", p.AuthorResponse},
		{"phase-merge", p.MergeWait},
	}

	total := p.Cycle
	sum := time.Duration(0)

	for _, span := range spans {
		sum += span.duration
	}

	total = max(total, sum)
	if total <= 0 {
		return nil
	}

	segments := make([]phaseSegment, 0, len(spans))
	for _, span := range spans {
		if span.duration <= 0 {
			continue
		}

		segments = append(segments, phaseSegment{
			Class: span.class,
			Width: templ.SafeCSS(fmt.Sprintf("width:%.2f%%", float64(span.duration)*100/float64(total))),
		})
	}

	return segments
}

func phaseSummary(p insight.Phases) string {
	return fmt.Sprintf("Draft %s · first review %s · author response %s · merge wait %s",
		formatDuration(p.Draft), formatDuration(p.FirstReviewWait),
		formatDuration(p.AuthorResponse), formatDuration(p.MergeWait))
}
