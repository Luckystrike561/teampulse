// Package web serves teampulse's pages, rendered with templ and refreshed
// in place with htmx.
package web

import (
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

// Store reads the stored pull requests.
type Store interface {
	ListPullRequests(ctx context.Context, since time.Time) ([]*model.PullRequest, error)
	// ListSyncedRanges lists the time each synced scope is stored over.
	ListSyncedRanges(ctx context.Context) ([]model.SyncedRange, error)
}

// Syncer runs and reports GitHub syncs.
type Syncer interface {
	Trigger()
	Status() collector.Status
}

// Settings are the rules pages apply.
type Settings struct {
	Location         *time.Location
	Members          []string
	QuietWorkingDays int
	StuckAfter       time.Duration
}

// Server renders the pages.
type Server struct {
	store    Store
	syncer   Syncer
	assets   *staticAssets
	now      func() time.Time
	settings Settings
}

// NewServer returns a server reading pull requests from store.
func NewServer(store Store, syncer Syncer, settings Settings) (*Server, error) {
	assets, err := newStaticAssets(static)
	if err != nil {
		return nil, err
	}

	return &Server{store: store, syncer: syncer, assets: assets, settings: settings, now: time.Now}, nil
}

// Routes registers the pages on mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.Handle("GET /static/", s.assets)
	mux.HandleFunc("GET /{$}", s.handleToday)
	mux.HandleFunc("GET /contributors", s.handleContributors)
	mux.HandleFunc("GET /repos", s.handleRepos)
	mux.HandleFunc("GET /people/{login}", s.handlePerson)
	mux.HandleFunc("GET /sync", s.handleSyncStatus)
	mux.HandleFunc("POST /sync", s.handleSync)
}

// render sends component as a page browsers must revalidate, so a page
// served after a deploy always names the static files' new fingerprints.
func (s *Server) render(w http.ResponseWriter, r *http.Request, component templ.Component) {
	w.Header().Set("Cache-Control", cacheRevalidate)

	if err := component.Render(r.Context(), w); err != nil {
		slog.ErrorContext(r.Context(), "couldn't render page", "error", err, "path", r.URL.Path)
	}
}

// page is the pull requests a page reads, narrowed to its repository, and
// every repository seen over its window for the picker. Previous reaches
// back one more window, for trends, which only HasEnoughHistory makes
// meaningful.
type page struct {
	PullRequests []*model.PullRequest
	Previous     []*model.PullRequest
	Repos        []string
	Filter       filter
	Since        time.Time
	Now          time.Time

	HasEnoughHistory bool
}

func (s *Server) loadPage(w http.ResponseWriter, r *http.Request, f filter) (page, bool) {
	now := s.now()
	since := now.AddDate(0, 0, -f.WindowDays)

	ranges, err := s.store.ListSyncedRanges(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "couldn't list synced ranges", "error", err)
		http.Error(w, "couldn't load pull requests", http.StatusInternalServerError)

		return page{}, false
	}

	all, err := s.store.ListPullRequests(r.Context(), insight.PreviousSince(since, now))
	if err != nil {
		slog.ErrorContext(r.Context(), "couldn't list pull requests", "error", err)
		http.Error(w, "couldn't load pull requests", http.StatusInternalServerError)

		return page{}, false
	}

	prs := insight.ListUpdatedSince(all, since)

	repos := insight.ListRepos(prs)
	if f.Repo != "" && !slices.Contains(repos, f.Repo) {
		repos = append(repos, f.Repo)
	}

	return page{
		PullRequests: inRepo(prs, f.Repo),
		Previous:     inRepo(all, f.Repo),
		Repos:        repos,
		Filter:       f,
		Since:        since,
		Now:          now,

		HasEnoughHistory: insight.CoversPreviousWindow(ranges, since, now),
	}, true
}

func (p page) previousOverview() *insight.Overview {
	if !p.HasEnoughHistory {
		return nil
	}

	overview := insight.OverviewOf(p.Previous, nil, insight.PreviousSince(p.Since, p.Now), p.Since)

	return &overview
}

func (p page) previousStatsByLogin(current []insight.PersonStats) map[string]insight.PersonStats {
	if !p.HasEnoughHistory {
		return nil
	}

	return insight.PreviousStatsByLogin(p.Previous, current, p.Since, p.Now)
}

func (p page) previousStatsOf(person insight.PersonStats) *insight.PersonStats {
	previous, ok := p.previousStatsByLogin([]insight.PersonStats{person})[person.Login]
	if !ok {
		return nil
	}

	return &previous
}

func inRepo(prs []*model.PullRequest, repo string) []*model.PullRequest {
	if repo == "" {
		return prs
	}

	return slices.DeleteFunc(prs, func(pr *model.PullRequest) bool { return pr.Repo != repo })
}

func (s *Server) syncView() syncView {
	status := s.syncer.Status()

	view := syncView{
		IsRunning: status.IsRunning, FinishedAt: status.FinishedAt, PausedUntil: status.PausedUntil, Synced: status.Synced,
	}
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
		Assets:        s.assets,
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
	stuck := insight.ListStuck(p.PullRequests, p.Now, s.settings.StuckAfter)
	bucketDays := insight.BucketDaysFor(f.WindowDays)
	s.render(w, r, todayPage(s.meta("Today", navToday, r, p), todayView{
		Now:              p.Now,
		Filter:           f,
		Overview:         insight.OverviewOf(p.PullRequests, stats, p.Since, p.Now),
		Previous:         p.previousOverview(),
		Throughput:       insight.ListBuckets(p.PullRequests, "", s.timeline(p, bucketDays)),
		CycleTrend:       insight.ListBuckets(p.PullRequests, "", s.timeline(p, cycleTrendBucketDays)),
		Blockers:         insight.ListBlockerCounts(p.PullRequests),
		OpenAges:         insight.ListOpenAges(p.PullRequests, p.Now),
		QuietWorkingDays: s.settings.QuietWorkingDays,
		StuckAfter:       s.settings.StuckAfter,
		CheckIns:         insight.ListCheckIns(stats, p.PullRequests, p.Since, p.Now, s.settings.QuietWorkingDays),
		Stuck:            stuck,
		StuckCount:       insight.CountStuck(stuck),
		RepoCount:        len(p.Repos),
		BucketDays:       bucketDays,
	}))
}

func (s *Server) timeline(p page, bucketDays int) insight.Timeline {
	return insight.Timeline{Since: p.Since, Now: p.Now, Location: s.settings.Location, Days: bucketDays}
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
		Now:         p.Now,
		Filter:      p.Filter,
		TimeZone:    s.settings.Location.String(),
		Stats:       stats,
		Previous:    p.previousStatsByLogin(stats),
		Medians:     insight.MediansOf(stats),
		ReviewPairs: insight.ListReviewPairs(p.PullRequests, p.Since, p.Now),
		Heatmap:     insight.HeatmapOf(p.PullRequests, "", p.Since, p.Now, s.settings.Location),
		Sort:        column,
	}))
}

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	f := parseFilter(r)
	f.Repo = ""

	p, ok := s.loadPage(w, r, f)
	if !ok {
		return
	}

	bucketDays := insight.BucketDaysFor(f.WindowDays)
	s.render(w, r, reposPage(s.meta("Repositories", navRepos, r, p), reposView{
		Now:        p.Now,
		Filter:     f,
		Repos:      insight.ListRepoStats(p.PullRequests, p.Since, p.Now, s.settings.StuckAfter),
		Activity:   insight.ListBucketsByRepo(p.PullRequests, s.timeline(p, bucketDays)),
		BucketDays: bucketDays,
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
	pairs := insight.ListReviewPairs(p.PullRequests, p.Since, p.Now)
	bucketDays := insight.BucketDaysFor(p.Filter.WindowDays)
	s.render(w, r, personPage(s.meta(login, navContributors, r, p), personView{
		Now:             p.Now,
		Filter:          p.Filter,
		Stats:           person,
		Previous:        p.previousStatsOf(person),
		Medians:         insight.MediansOf(everyone),
		Authored:        insight.ListAuthored(p.PullRequests, login, p.Since, p.Now),
		AwaitingThem:    insight.ListAwaitingReview(p.PullRequests, login, p.Now),
		ReviewedBy:      insight.ListReviewersOf(pairs, login),
		ReviewsFor:      insight.ListAuthorsReviewedBy(pairs, login),
		Activity:        insight.ListBuckets(p.PullRequests, login, s.timeline(p, bucketDays)),
		Heatmap:         insight.HeatmapOf(p.PullRequests, login, p.Since, p.Now, s.settings.Location),
		QuietWorkDays:   insight.WorkingDaysBetween(person.LastActivity, p.Now),
		OffHoursPercent: insight.OffHoursPercent(p.PullRequests, login, p.Since, p.Now, s.settings.Location),
		TimeZone:        s.settings.Location.String(),
		BucketDays:      bucketDays,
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
