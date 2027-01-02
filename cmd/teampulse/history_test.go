package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

const (
	notEnoughHistory       = "not enough history to compare"
	notEnoughHistoryNotice = "Not enough history to compare with the window before."
)

// trendReply keeps the objects as maps, so a test sees which keys a client
// receives.
type trendReply struct {
	Previous         map[string]any `json:"previous"`
	HasEnoughHistory *bool          `json:"has_enough_history"`
}

func (s *teampulseServer) assertNoTrend(t *testing.T, days int) {
	t.Helper()

	contributors := s.getText(t.Context(), t, fmt.Sprintf("/contributors?window=%d", days))
	assert.Contains(t, contributors, notEnoughHistoryNotice)
	assert.NotContains(t, contributors, "+1")

	person := s.getText(t.Context(), t, fmt.Sprintf("/people/fictional-birch?window=%d", days))
	assert.Contains(t, person, "Merged 1 "+notEnoughHistory)
	assert.NotContains(t, person, "the window before")

	for tool, arguments := range trendTools(days) {
		reply := callTool[map[string]any](t, s, tool, arguments)
		assert.Equal(t, false, reply["has_enough_history"], tool)
		assert.NotContains(t, reply, "previous", tool)
	}
}

// assertTrend expects the one pull request fictional-birch merged ten days
// ago, after a window without any activity.
func (s *teampulseServer) assertTrend(t *testing.T, days int) {
	t.Helper()

	contributors := s.getText(t.Context(), t, fmt.Sprintf("/contributors?window=%d", days))
	assert.NotContains(t, contributors, notEnoughHistoryNotice)
	assert.Contains(t, contributors, "1 fictional-birch 1 +1 ")

	person := s.getText(t.Context(), t, fmt.Sprintf("/people/fictional-birch?window=%d", days))
	assert.NotContains(t, person, notEnoughHistory)
	assert.Contains(t, person, "Merged 1 +1 vs the window before")
	assert.Contains(t, person, "Reviews 0 same as the window before")

	for tool, arguments := range trendTools(days) {
		reply := callTool[trendReply](t, s, tool, arguments)
		if assert.NotNil(t, reply.HasEnoughHistory, tool) {
			assert.True(t, *reply.HasEnoughHistory, tool)
		}

		assert.NotEmpty(t, reply.Previous, tool)
	}
}

func trendTools(days int) map[string]map[string]any {
	return map[string]map[string]any{
		"list_contributors": {"window_days": days},
		"get_person":        {"window_days": days, "login": "fictional-birch"},
	}
}

func TestEndToEnd_firstSyncWithDefaultHistoryHasNo90DayTrend(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	server.assertNoTrend(t, 90)
}

func TestEndToEnd_coveredWindowShowsItsTrendAfterATimeWithoutActivity(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	server.assertTrend(t, 30)

	for _, path := range []string{"/", "/?window=90"} {
		overview := server.getText(t.Context(), t, path)
		assert.Contains(t, overview, "Merged 1 last 30 days, +1 ", path)
		assert.NotContains(t, overview, notEnoughHistory, path)
	}
}

func TestEndToEnd_overviewHasNoTrendWithoutEnoughHistory(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t),
		"TEAMPULSE_SYNC_HISTORY_DAYS=30")
	server.waitForText(t, "/sync", "Synced")

	overview := server.getText(t.Context(), t, "/")
	assert.Contains(t, overview, "Merged 1 last 30 days, "+notEnoughHistory)
	assert.Contains(t, overview, "Reviews 1 last 30 days, "+notEnoughHistory)
	assert.NotContains(t, overview, "+1")
}

func TestEndToEnd_databaseOfThePreviousVersionClaimsNoHistory(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	databasePath := newDatabasePath(t)
	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Synced")
	server.stop(t)
	goBackToSchema3(t, databasePath)

	server = startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Synced")

	assertShowsOrchard(t, server)
	server.assertNoTrend(t, 30)
}

func goBackToSchema3(t *testing.T, databasePath string) {
	t.Helper()

	conn, err := sql.Open("sqlite", "file:"+databasePath)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(),
		"DROP TABLE last_successful_syncs; DROP TABLE scope_histories; PRAGMA user_version = 3;")
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}

func TestEndToEnd_restartKeepsTrendsWhileGitHubIsDown(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	databasePath := newDatabasePath(t)
	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Synced")
	server.stop(t)
	github.breakWith(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fictional outage", http.StatusBadGateway)
	})

	server = startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Sync failed")

	assert.Contains(t, server.getText(t.Context(), t, "/contributors"), "1 fictional-birch 1 +1 ")
}
