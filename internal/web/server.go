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
	defaultColumn     = insight.ColumnMerged
	navToday          = "today"
	navContributors   = "contributors"
	navRepos          = "repos"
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

// Settings are the rules pages apply.
type Settings struct {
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
	mux.HandleFunc("GET /contributors", s.handleContributors)
	mux.HandleFunc("GET /repos", s.handleRepos)
	mux.HandleFunc("GET /people/{login}", s.handlePerson)
	mux.HandleFunc("GET /sync", s.handleSyncStatus)
	mux.HandleFunc("POST /sync", s.handleSync)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, component templ.Component) {
	if err := component.Render(r.Context(), w); err != nil {
		slog.ErrorContext(r.Context(), "couldn't render page", "error", err, "path", r.URL.Path)
	}
}

// page is the pull requests a page reads, narrowed to its repository, and
// every repository seen over its window for the picker.
type page struct {
	PullRequests []*model.PullRequest
	Repos        []string
	Filter       filter
	Since        time.Time
	Now          time.Time
}

func (s *Server) loadPage(w http.ResponseWriter, r *http.Request, f filter) (page, bool) {
	now := s.now()
	since := now.AddDate(0, 0, -f.WindowDays)

	prs, err := s.prs.ListPullRequests(r.Context(), since)
	if err != nil {
		slog.ErrorContext(r.Context(), "couldn't list pull requests", "error", err)
		http.Error(w, "couldn't load pull requests", http.StatusInternalServerError)

		return page{}, false
	}

	repos := insight.ListRepos(prs)
	if f.Repo != "" && !slices.Contains(repos, f.Repo) {
		repos = append(repos, f.Repo)
	}

	return page{PullRequests: inRepo(prs, f.Repo), Repos: repos, Filter: f, Since: since, Now: now}, true
}

func inRepo(prs []*model.PullRequest, repo string) []*model.PullRequest {
	if repo == "" {
		return prs
	}

	return slices.DeleteFunc(prs, func(pr *model.PullRequest) bool { return pr.Repo != repo })
}

func (s *Server) syncView() syncView {
	status := s.syncer.Status()

	view := syncView{IsRunning: status.IsRunning, FinishedAt: status.FinishedAt, Synced: status.Synced}
	if status.Err != nil {
		view.Error = status.Err.Error()
	}

	return view
}

func (s *Server) meta(title, active string, r *http.Request, p page) pageMeta {
	return pageMeta{
		Title:         title,
		Active:        active,
		Path:          r.URL.Path,
		Repos:         p.Repos,
		Filter:        p.Filter,
		Sync:          s.syncView(),
		HasRepoPicker: active != navRepos,
	}
}

func parseFilter(r *http.Request) filter {
	return filter{Repo: r.URL.Query().Get("repo"), WindowDays: parseWindow(r)}
}

func parseWindow(r *http.Request) int {
	days, err := strconv.Atoi(r.URL.Query().Get("window"))
	if err != nil || !slices.Contains(windowDays, days) {
		return defaultWindowDays
	}

	return days
}

func (s *Server) handleToday(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	f.WindowDays = defaultWindowDays

	p, ok := s.loadPage(w, r, f)
	if !ok {
		return
	}

	stats := insight.ListPersonStats(p.PullRequests, s.settings.Members, p.Since, p.Now)
	s.render(w, r, todayPage(s.meta("Today", navToday, r, p), todayView{
		Now:              p.Now,
		Filter:           f,
		Overview:         insight.OverviewOf(p.PullRequests, stats, p.Since, p.Now),
		QuietWorkingDays: s.settings.QuietWorkingDays,
		StuckAfter:       s.settings.StuckAfter,
		CheckIns:         insight.ListCheckIns(stats, p.PullRequests, p.Since, p.Now, s.settings.QuietWorkingDays),
		Stuck:            insight.ListStuck(p.PullRequests, p.Now, s.settings.StuckAfter),
		RepoCount:        len(p.Repos),
	}))
}

func (s *Server) handleContributors(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadPage(w, r, parseFilter(r))
	if !ok {
		return
	}

	column := insight.ParseColumn(r.URL.Query().Get("sort"))
	if column == insight.ColumnUnspecified {
		column = defaultColumn
	}

	stats := insight.ListPersonStats(p.PullRequests, s.settings.Members, p.Since, p.Now)
	insight.SortPersonStats(stats, column)

	meta := s.meta("Contributors", navContributors, r, p)
	if column != defaultColumn {
		meta.Sort = column.Key()
	}

	s.render(w, r, contributorsPage(meta, contributorsView{
		Now:     p.Now,
		Filter:  p.Filter,
		Stats:   stats,
		Medians: insight.MediansOf(stats),
		Sort:    column,
	}))
}

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	f.Repo = ""

	p, ok := s.loadPage(w, r, f)
	if !ok {
		return
	}

	s.render(w, r, reposPage(s.meta("Repositories", navRepos, r, p), reposView{
		Now:    p.Now,
		Filter: f,
		Repos:  insight.ListRepoStats(p.PullRequests, p.Since, p.Now, s.settings.StuckAfter),
	}))
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")

	p, ok := s.loadPage(w, r, parseFilter(r))
	if !ok {
		return
	}

	everyone := insight.ListPersonStats(p.PullRequests, s.settings.Members, p.Since, p.Now)
	person := insight.ListPersonStats(p.PullRequests, []string{login}, p.Since, p.Now)[0]
	s.render(w, r, personPage(s.meta(login, navContributors, r, p), personView{
		Now:           p.Now,
		Filter:        p.Filter,
		Stats:         person,
		Medians:       insight.MediansOf(everyone),
		Authored:      authoredBy(p.PullRequests, login, p.Since, p.Now),
		AwaitingThem:  awaitingReviewFrom(p.PullRequests, login, p.Now),
		QuietWorkDays: insight.WorkingDaysBetween(person.LastActivity, p.Now),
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
