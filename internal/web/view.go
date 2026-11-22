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
)

type syncView struct {
	FinishedAt time.Time
	Error      string
	Synced     int
	IsRunning  bool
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
	Now              time.Time
	Filter           filter
	CheckIns         []insight.CheckIn
	Stuck            []insight.StuckPullRequest
	Overview         insight.Overview
	QuietWorkingDays int
	StuckAfter       time.Duration
	RepoCount        int
}

type contributorsView struct {
	Now     time.Time
	Filter  filter
	Stats   []insight.PersonStats
	Medians insight.Medians
	Sort    insight.Column
}

type reposView struct {
	Now    time.Time
	Filter filter
	Repos  []insight.RepoStats
}

type personView struct {
	Now           time.Time
	Filter        filter
	Authored      []authoredRow
	AwaitingThem  []insight.StuckPullRequest
	Stats         insight.PersonStats
	Medians       insight.Medians
	QuietWorkDays int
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

	return templ.SafeCSS(fmt.Sprintf("width:%.1f%%", float64(count)*100/float64(highest)))
}

// tone colours a value: good, bad, warn or neutral when empty.
type tone string

const (
	toneNeutral tone = ""
	toneGood    tone = "good"
	toneBad     tone = "bad"
	toneWarn    tone = "warn"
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
			Median: formatMedian(m.Cycle),
			Note:   durationNote(s.MedianCycle, m.Cycle),
		},
		{
			Label:  "Review response (request → review)",
			Person: formatMedian(s.MedianReviewResponse),
			Median: formatMedian(m.ReviewResponse),
			Note:   durationNote(s.MedianReviewResponse, m.ReviewResponse),
		},
		{
			Label:  "PR size",
			Person: size,
			Median: strconv.Itoa(m.Size) + " lines",
			Note: countNote(s.MedianSize, m.Size,
				note{Text: "larger PRs than the median", Tone: toneWarn},
				note{Text: "smaller PRs than the median", Tone: toneGood}),
		},
		{
			Label:  "Opened as draft",
			Person: strconv.Itoa(s.DraftPercent) + "%",
			Median: strconv.Itoa(m.DraftPercent) + "%",
		},
		{
			Label:  "Reviews given",
			Person: strconv.Itoa(s.Reviews),
			Median: strconv.Itoa(m.Reviews),
			Note: countNote(s.Reviews, m.Reviews,
				note{Text: "reviews more than the median", Tone: toneGood},
				note{Text: "reviews less than the median", Tone: toneBad}),
		},
		{
			Label:  "Active days",
			Person: strconv.Itoa(s.ActiveDays),
			Median: strconv.Itoa(m.ActiveDays),
			Note: countNote(s.ActiveDays, m.ActiveDays,
				note{Text: "more active days than the median", Tone: toneGood},
				note{Text: "fewer active days than the median", Tone: toneBad}),
		},
	}
}

const badgeClass = "badge"

func blockerClass(kind insight.BlockerKind) string {
	switch kind {
	case insight.BlockerKindChecksFailing:
		return badgeClass + " bad"
	case insight.BlockerKindAwaitingReview, insight.BlockerKindNoReviewer:
		return badgeClass + " warn"
	case insight.BlockerKindAwaitingAuthor, insight.BlockerKindAwaitingMerge:
		return badgeClass + " info"
	case insight.BlockerKindDraft, insight.BlockerKindUnspecified:
		return badgeClass
	default:
		return badgeClass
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
