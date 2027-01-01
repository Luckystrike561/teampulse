package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

type idleSyncer struct{ triggered int }

func (s *idleSyncer) Trigger() { s.triggered++ }

func (s *idleSyncer) Status() collector.Status {
	return collector.Status{FinishedAt: now.Add(-time.Hour)}
}

func fixturePullRequests() storedPullRequests {
	opened := now.Add(-72 * time.Hour)
	merged := now.Add(-24 * time.Hour)
	mergedLastMonth := now.AddDate(0, 0, -45)

	return storedPullRequests{
		{
			ID: "1", Repo: "acme/api", Number: 1, Title: "Add billing", Author: "ann",
			State: model.PullRequestStateOpen, Checks: model.CheckStateSuccess,
			CreatedAt: opened, ReadyAt: opened, UpdatedAt: opened.Add(time.Hour),
			PendingReviewers: []string{"bob"},
			Events: []model.Event{
				{At: opened, Kind: model.EventKindReviewRequested, Actor: "ann", Subject: "bob"},
				{At: opened.Add(time.Hour), Kind: model.EventKindCommit, Actor: "ann"},
			},
		},
		{
			ID: "2", Repo: "acme/web", Number: 2, Title: "Fix login", Author: "bob",
			State: model.PullRequestStateMerged, Additions: 10, Deletions: 4,
			CreatedAt: merged.Add(-10 * time.Hour), ReadyAt: merged.Add(-10 * time.Hour),
			MergedAt: merged, UpdatedAt: merged,
			Events: []model.Event{
				{At: merged.Add(-2 * time.Hour), Kind: model.EventKindReviewed, Actor: "ann",
					Subject: model.ReviewVerdictApproved},
				{At: merged, Kind: model.EventKindMerged, Actor: "bob"},
			},
		},
		{
			ID: "3", Repo: "acme/web", Number: 3, Title: "Old fix", Author: "bob",
			State:     model.PullRequestStateMerged,
			CreatedAt: mergedLastMonth.Add(-time.Hour), ReadyAt: mergedLastMonth.Add(-time.Hour),
			MergedAt: mergedLastMonth, UpdatedAt: mergedLastMonth,
		},
	}
}

func connect(t *testing.T, syncer Syncer) *mcp.ClientSession {
	t.Helper()

	return connectTo(t, fixturePullRequests(), syncer)
}

func connectTo(t *testing.T, store Store, syncer Syncer) *mcp.ClientSession {
	t.Helper()

	settings := Settings{Location: time.UTC, QuietWorkingDays: 3, StuckAfter: 24 * time.Hour}
	server := NewServer(store, syncer, settings,
		WithClock(func() time.Time { return now }))
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.MCPServer().Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = clientSession.Close() })

	return clientSession
}

func structured[T any](t *testing.T, result *mcp.CallToolResult) T {
	t.Helper()

	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)

	var output T
	require.NoError(t, json.Unmarshal(raw, &output))

	return output
}

func TestServer_tools(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		tool      string
		arguments map[string]any
		wantError bool
	}{
		{name: "Success overview", tool: "get_overview"},
		{name: "Success activity of one person", tool: "get_activity",
			arguments: map[string]any{"login": "bob", "window_days": 7}},
		{name: "Success check-ins narrowed to a repository", tool: "list_check_ins",
			arguments: map[string]any{"repo": "acme/web", "window_days": 7}},
		{name: "Success stuck pull requests", tool: "list_stuck_pull_requests"},
		{name: "Success contributors sorted by cycle", tool: "list_contributors",
			arguments: map[string]any{"sort": "cycle"}},
		{name: "Success person", tool: "get_person", arguments: map[string]any{"login": "bob"}},
		{name: "Success repositories", tool: "list_repositories", arguments: map[string]any{"window_days": 90}},
		{name: "Success review pairs", tool: "list_review_pairs", arguments: map[string]any{"repo": "acme/web"}},
		{name: "Success sync status", tool: "get_sync_status"},
		{name: "Success start sync", tool: "start_sync"},
		{name: "Error unknown repository", tool: "get_overview",
			arguments: map[string]any{"repo": "acme/nope"}, wantError: true},
		{name: "Error window too long", tool: "list_check_ins",
			arguments: map[string]any{"window_days": 400}, wantError: true},
		{name: "Error unknown sort", tool: "list_contributors",
			arguments: map[string]any{"sort": "lines"}, wantError: true},
		{name: "Error empty login", tool: "get_person",
			arguments: map[string]any{"login": " "}, wantError: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			session := connect(t, &idleSyncer{})

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: c.tool, Arguments: c.arguments})

			require.NoError(t, err)
			assert.Equal(t, c.wantError, result.IsError, "content: %v", result.Content)
		})
	}
}

func TestServer_listStuckPullRequests(t *testing.T) {
	t.Parallel()

	session := connect(t, &idleSyncer{})

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_stuck_pull_requests"})

	require.NoError(t, err)
	output := structured[stuckOutput](t, result)
	require.Len(t, output.PullRequests, 1)
	assert.Equal(t, "acme/api", output.PullRequests[0].PullRequest.Repo)
	assert.Equal(t, "waiting for review", output.PullRequests[0].Blocker.Reason)
	assert.Equal(t, []string{"bob"}, output.PullRequests[0].Blocker.WaitingOn)
	assert.InDelta(t, 71.0, output.PullRequests[0].Blocker.AgeHours, 0.001)
}

func TestServer_getActivity(t *testing.T) {
	t.Parallel()

	session := connect(t, &idleSyncer{})

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "get_activity", Arguments: map[string]any{"window_days": 90},
	})

	require.NoError(t, err)
	output := structured[activityOutput](t, result)
	assert.Equal(t, 7, output.BucketDays)
	require.Len(t, output.Buckets, 13)

	merged := 0
	for _, bucket := range output.Buckets {
		merged += bucket.Merged
	}

	assert.Equal(t, 2, merged)
	require.Len(t, output.ByWeekdayHour, 7)
	assert.Len(t, output.ByWeekdayHour[0], 24)
}

func TestServer_getPerson(t *testing.T) {
	t.Parallel()

	session := connect(t, &idleSyncer{})

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "get_person", Arguments: map[string]any{"login": "bob"},
	})

	require.NoError(t, err)
	output := structured[personOutput](t, result)
	assert.Equal(t, 1, output.Stats.Merged)
	assert.Equal(t, 1, output.Previous.Merged, "the pull request merged 45 days ago")
	assert.Equal(t, []reviewCountOutput{{Login: "ann", Reviews: 1}}, output.ReviewedBy)
	assert.Equal(t, "UTC", output.TimeZone)
}

func TestServer_startSync(t *testing.T) {
	t.Parallel()

	syncer := &idleSyncer{}
	session := connect(t, syncer)

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "start_sync"})

	require.NoError(t, err)
	assert.Equal(t, 1, syncer.triggered)
	assert.True(t, structured[syncStatusOutput](t, result).IsRunning)
}

func TestRequireBearerToken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		authorization string
		wantStatus    int
	}{
		{name: "Success matching token", authorization: "Bearer s3cret", wantStatus: http.StatusNoContent},
		{name: "Error wrong token", authorization: "Bearer other", wantStatus: http.StatusUnauthorized},
		{name: "Error other scheme", authorization: "Basic s3cret", wantStatus: http.StatusUnauthorized},
		{name: "Error missing header", wantStatus: http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			handler := RequireBearerToken("s3cret", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)
			if c.authorization != "" {
				req.Header.Set("Authorization", c.authorization)
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)

			assert.Equal(t, c.wantStatus, recorder.Code)
		})
	}
}
