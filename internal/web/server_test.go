package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/model"
)

var now = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

type storedPullRequests []*model.PullRequest

func (s storedPullRequests) ListPullRequests(context.Context, time.Time) ([]*model.PullRequest, error) {
	return append([]*model.PullRequest(nil), s...), nil
}

func (storedPullRequests) ListSyncedRanges(context.Context) ([]model.SyncedRange, error) {
	return []model.SyncedRange{{From: now.AddDate(-3, 0, 0), To: now, IsCaughtUp: true}}, nil
}

type storeWithHistory struct {
	storedPullRequests

	ranges []model.SyncedRange
}

func (s storeWithHistory) ListSyncedRanges(context.Context) ([]model.SyncedRange, error) {
	return s.ranges, nil
}

type idleSyncer struct{}

func (idleSyncer) Trigger() {}

func (idleSyncer) Status() collector.Status {
	return collector.Status{FinishedAt: now.Add(-time.Hour)}
}

// stuckPullRequests holds one pull request waiting for a requested
// reviewer and two nobody was asked to review, all stuck for two days.
func stuckPullRequests() storedPullRequests {
	opened := now.Add(-48 * time.Hour)
	pullRequest := func(number int, title string, pendingReviewers ...string) *model.PullRequest {
		return &model.PullRequest{
			ID: title, Repo: "acme/api", Number: number, Title: title, Author: "ann",
			State: model.PullRequestStateOpen, Checks: model.CheckStateSuccess,
			CreatedAt: opened, ReadyAt: opened, UpdatedAt: opened,
			PendingReviewers: pendingReviewers,
		}
	}

	return storedPullRequests{
		pullRequest(1, "Add billing", "bob"),
		pullRequest(2, "Fix login"),
		pullRequest(3, "Bump deps"),
	}
}

func newTestServer(t *testing.T) *Server {
	t.Helper()

	return newTestServerOf(t, stuckPullRequests())
}

func newTestServerOf(t *testing.T, store Store) *Server {
	t.Helper()

	server, err := NewServer(store, idleSyncer{},
		Settings{Location: time.UTC, QuietWorkingDays: 3, StuckAfter: 24 * time.Hour})
	require.NoError(t, err)

	server.now = func() time.Time { return now }

	return server
}

func request(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()

	return requestFrom(t, newTestServer(t), path)
}

func requestFrom(t *testing.T, server *Server, path string) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	server.Routes(mux)

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))

	return recorder
}

func get(t *testing.T, path string) string {
	t.Helper()

	recorder := request(t, path)
	require.Equal(t, http.StatusOK, recorder.Code)

	return recorder.Body.String()
}

func TestServer_handleToday(t *testing.T) {
	t.Parallel()

	body := get(t, "/")

	assert.Contains(t, body, `<div class="stat-label">Stuck</div><div class="stat-value">1</div>`)

	start := strings.Index(body, "<h2>Stuck pull requests</h2>")
	require.NotEqual(t, -1, start)
	list, _, found := strings.Cut(body[start:], "</section>")
	require.True(t, found)

	assert.Equal(t, 3, strings.Count(list, `<li class="row">`))
	assert.Equal(t, 2, strings.Count(list, ">review not requested</span>"))
	assert.Equal(t, 1, strings.Count(list, ">waiting for review</span>"))
	assert.NotContains(t, body, "no reviewer requested")
}

func TestServer_handleRepos(t *testing.T) {
	t.Parallel()

	assert.Contains(t, get(t, "/repos"), `<dt>Stuck</dt><dd class="bad">1</dd>`)
}

func TestServer_pagesReferenceFingerprintedStaticFiles(t *testing.T) {
	t.Parallel()

	recorder := request(t, "/")
	require.Equal(t, http.StatusOK, recorder.Code)

	for _, name := range []string{"favicon.svg", "style.css", "htmx.min.js"} {
		content, err := static.ReadFile("static/" + name)
		require.NoError(t, err)

		url := "/static/" + name + "?v=" + fingerprint(content)
		assert.Contains(t, recorder.Body.String(), `="`+url+`"`)

		asset := request(t, url)
		require.Equal(t, http.StatusOK, asset.Code)
		assert.Equal(t, "public, max-age=31536000, immutable", asset.Header().Get("Cache-Control"))
		assert.Equal(t, `"`+fingerprint(content)+`"`, asset.Header().Get("ETag"))
		assert.Equal(t, content, asset.Body.Bytes())
	}
}

func TestServer_pagesRevalidate(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/", "/contributors", "/repos", "/people/ann", "/sync"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			recorder := request(t, path)

			require.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, "no-cache", recorder.Header().Get("Cache-Control"))
			assert.NotRegexp(t, `"/static/[^"?]*"`, recorder.Body.String(), "a static file referenced without fingerprint")
		})
	}
}
