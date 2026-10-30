// Package web serves teampulse's pages, rendered with templ and refreshed
// in place with htmx.
package web

import (
	"cmp"
	"context"
	"embed"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/a-h/templ"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/insight"
	"github.com/Luckystrike561/teampulse/internal/model"
)

//go:embed static
var static embed.FS

var windowDays = []int{7, 30, 90}

const (
	defaultWindowDays = 30
	navToday          = "today"
	navTeam           = "team"
)

// PullRequestLister reads the stored pull requests.
type PullRequestLister interface {
	ListPullRequests(ctx context.Context, since time.Time) ([]*model.PullRequest, error)
}

// Syncer runs and reports GitHub syncs.
type Syncer interface {
	Trigger()
	Status() collector.Status
}

// Settings are the team rules pages apply.
type Settings struct {
	Scope            string
	Members          []string
	QuietWorkingDays int
	StuckAfter       time.Duration
}

// Server renders the pages.
type Server struct {
	prs      PullRequestLister
	syncer   Syncer
	now      func() time.Time
	settings Settings
}

// NewServer returns a server reading pull requests from prs.
func NewServer(prs PullRequestLister, syncer Syncer, settings Settings) *Server {
	return &Server{prs: prs, syncer: syncer, settings: settings, now: time.Now}
}

// Routes registers the pages on mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.Handle("GET /static/", http.FileServerFS(static))
	mux.HandleFunc("GET /{$}", s.handleToday)
	mux.HandleFunc("GET /team", s.handleTeam)
	mux.HandleFunc("GET /people/{login}", s.handlePerson)
	mux.HandleFunc("GET /sync", s.handleSyncStatus)
	mux.HandleFunc("POST /sync", s.handleSync)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, component templ.Component) {
	if err := component.Render(r.Context(), w); err != nil {
		slog.ErrorContext(r.Context(), "couldn't render page", "error", err, "path", r.URL.Path)
	}
}

func (s *Server) loadPullRequests(
	w http.ResponseWriter, r *http.Request, since time.Time,
) ([]*model.PullRequest, bool) {
	prs, err := s.prs.ListPullRequests(r.Context(), since)
	if err != nil {
		slog.ErrorContext(r.Context(), "couldn't list pull requests", "error", err)
		http.Error(w, "couldn't load pull requests", http.StatusInternalServerError)

		return nil, false
	}

	return prs, true
}

func (s *Server) syncView() syncView {
	status := s.syncer.Status()

	view := syncView{IsRunning: status.IsRunning, FinishedAt: status.FinishedAt, Synced: status.Synced}
	if status.Err != nil {
		view.Error = status.Err.Error()
	}

	return view
}

func (s *Server) meta(title, active string) pageMeta {
	return pageMeta{Title: title, Active: active, Scope: s.settings.Scope, Sync: s.syncView()}
}

func (s *Server) handleToday(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	since := now.AddDate(0, 0, -defaultWindowDays)

	prs, ok := s.loadPullRequests(w, r, since)
	if !ok {
		return
	}

	stats := insight.ListPersonStats(prs, s.settings.Members, since, now)
	s.render(w, r, todayPage(s.meta("Today", navToday), todayView{
		Now:              now,
		QuietWorkingDays: s.settings.QuietWorkingDays,
		StuckAfter:       s.settings.StuckAfter,
		CheckIns:         insight.ListCheckIns(stats, prs, since, now, s.settings.QuietWorkingDays),
		Stuck:            insight.ListStuck(prs, now, s.settings.StuckAfter),
	}))
}

func parseWindow(r *http.Request) int {
	days, err := strconv.Atoi(r.URL.Query().Get("window"))
	if err != nil || !slices.Contains(windowDays, days) {
		return defaultWindowDays
	}

	return days
}

func (s *Server) handleTeam(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	window := parseWindow(r)
	since := now.AddDate(0, 0, -window)

	prs, ok := s.loadPullRequests(w, r, since)
	if !ok {
		return
	}

	column := insight.ParseColumn(r.URL.Query().Get("sort"))
	if column == insight.ColumnUnspecified {
		column = insight.ColumnMerged
	}

	stats := insight.ListPersonStats(prs, s.settings.Members, since, now)
	insight.SortPersonStats(stats, column)
	s.render(w, r, teamPage(s.meta("Team", navTeam), teamView{
		Now:        now,
		Stats:      stats,
		Medians:    insight.TeamMediansOf(stats),
		Sort:       column,
		WindowDays: window,
	}))
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")
	now := s.now()
	window := parseWindow(r)
	since := now.AddDate(0, 0, -window)

	prs, ok := s.loadPullRequests(w, r, since)
	if !ok {
		return
	}

	team := insight.ListPersonStats(prs, s.settings.Members, since, now)
	person := insight.ListPersonStats(prs, []string{login}, since, now)[0]
	s.render(w, r, personPage(s.meta(login, navTeam), personView{
		Now:           now,
		Stats:         person,
		Medians:       insight.TeamMediansOf(team),
		WindowDays:    window,
		Authored:      authoredBy(prs, login, since, now),
		AwaitingThem:  awaitingReviewFrom(prs, login, now),
		QuietWorkDays: insight.WorkingDaysBetween(person.LastActivity, now),
	}))
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, syncStatus(s.syncView()))
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	s.syncer.Trigger()
	view := s.syncView()
	view.IsRunning = true
	s.render(w, r, syncStatus(view))
}

// authoredRow is a pull request with its phases, for a person's page.
type authoredRow struct {
	PullRequest *model.PullRequest
	Phases      insight.Phases
	Blocker     insight.Blocker
}

func authoredBy(prs []*model.PullRequest, login string, since, now time.Time) []authoredRow {
	var rows []authoredRow

	for _, pr := range prs {
		if pr.Author != login || (!pr.IsOpen() && pr.UpdatedAt.Before(since)) {
			continue
		}

		row := authoredRow{PullRequest: pr, Phases: insight.PhasesOf(pr, now)}
		if pr.IsOpen() {
			row.Blocker = insight.BlockerOf(pr)
		}

		rows = append(rows, row)
	}

	slices.SortStableFunc(rows, func(a, b authoredRow) int {
		if a.PullRequest.IsOpen() != b.PullRequest.IsOpen() {
			if a.PullRequest.IsOpen() {
				return -1
			}

			return 1
		}

		return b.PullRequest.UpdatedAt.Compare(a.PullRequest.UpdatedAt)
	})

	return rows
}

// awaitingReviewFrom includes drafts: a review request on a draft is still
// a request the reviewer sees in their queue.
func awaitingReviewFrom(prs []*model.PullRequest, login string, now time.Time) []insight.StuckPullRequest {
	var waiting []insight.StuckPullRequest

	for _, pr := range prs {
		if !pr.IsOpen() || !slices.Contains(pr.PendingReviewers, login) {
			continue
		}

		requested := insight.LastReviewRequest(pr, login)
		waiting = append(waiting, insight.StuckPullRequest{
			PullRequest: pr,
			Blocker:     insight.Blocker{Kind: insight.BlockerKindAwaitingReview, Waiting: []string{login}, Since: requested},
			Age:         now.Sub(requested),
		})
	}

	slices.SortFunc(waiting, func(a, b insight.StuckPullRequest) int { return cmp.Compare(b.Age, a.Age) })

	return waiting
}
