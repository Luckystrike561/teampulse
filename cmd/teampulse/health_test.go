package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/github"
	"github.com/Luckystrike561/teampulse/internal/store"
)

const (
	lastSuccessMetric = "teampulse_last_successful_sync_timestamp_seconds"

	// refusingAddress is a port nothing listens on.
	refusingAddress = "http://127.0.0.1:1/graphql"

	syncFailed = "Sync failed"
	syncPaused = "Paused until"

	badCredentials    = "Bad credentials"
	missingPermission = "Resource not accessible by personal access token"
)

// refuse answers like GitHub refusing a query for reason while the token has
// pointsLeft.
func refuse(status, pointsLeft int, reason string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Ratelimit-Limit", "5000")
		w.Header().Set("X-Ratelimit-Remaining", strconv.Itoa(pointsLeft))
		w.Header().Set("X-Ratelimit-Reset", strconv.FormatInt(time.Now().Add(40*time.Minute).Unix(), 10))
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"message":%q}`, reason)
	}
}

func refuseUntilRetryAfter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "120")
	refuse(http.StatusForbidden, 4999, "")(w, r)
}

var (
	refusePermission     = refuse(http.StatusForbidden, 4999, missingPermission)
	refusePrimaryLimit   = refuse(http.StatusForbidden, 0, "API rate limit exceeded for user ID 1.")
	refuseSecondaryLimit = refuse(http.StatusForbidden, 4999, "You have exceeded a secondary rate limit.")
	refuseTooMany        = refuse(http.StatusTooManyRequests, 4999, "")
)

func hangUp(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = conn.Close() // the client sees the connection end either way
	}
}

// probe requests a URL made for monitoring and checks that the whole reply,
// headers included, gives nothing away.
func (s *teampulseServer) probe(t *testing.T, path string) (int, string) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.url+path, nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())

	reply := strings.ToLower(fmt.Sprint(response.Header, string(body)))
	for _, sensitive := range []string{
		fakeToken, webhookSecret, mcpToken, "another-token",
		fakeOwner, "harvest", "irrigation", "org:", "maple", "birch", "cedar",
		"couldn't", "github", "credentials", "accessible", "rate limit", "outage", "refused", "forbidden", "unauthorized",
		"sqlite", "not a database", ".db", "/tmp",
	} {
		assert.NotContains(t, reply, sensitive, path)
	}

	return response.StatusCode, string(body)
}

func (s *teampulseServer) assertHealthy(t *testing.T) {
	t.Helper()

	status, body := s.probe(t, "/healthz")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok\n", body)
}

// listLastSuccesses lists the values of the metric, none when it is absent.
func (s *teampulseServer) listLastSuccesses(t *testing.T) []int64 {
	t.Helper()

	status, body := s.probe(t, "/metrics")
	require.Equal(t, http.StatusOK, status)

	values := []int64{}

	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, "#") {
			continue
		}

		value, isLastSuccess := strings.CutPrefix(strings.TrimSpace(line), lastSuccessMetric+" ")
		require.True(t, isLastSuccess, "unexpected metric %q", line)

		seconds, err := strconv.ParseInt(value, 10, 64)
		require.NoError(t, err)

		values = append(values, seconds)
	}

	return values
}

func (s *teampulseServer) syncNow(t *testing.T) {
	t.Helper()

	status, _ := send(t, s.newPost(t, "/sync", ""))
	require.Equal(t, http.StatusOK, status)
}

// waitForSuccessAfter returns once a sync succeeded in a later second than
// the one of previous.
func (s *teampulseServer) waitForSuccessAfter(t *testing.T, previous int64) {
	t.Helper()

	require.Eventually(t, func() bool {
		values := s.listLastSuccesses(t)

		return len(values) == 1 && values[0] > previous
	}, waitTimeout, pollInterval)
}

// waitForSecondAfter makes a value recorded from now on differ from previous.
func waitForSecondAfter(t *testing.T, previous int64) {
	t.Helper()

	require.Eventually(t, func() bool { return time.Now().Unix() > previous }, waitTimeout, pollInterval)
}

type syncStatusReply struct {
	Error       string    `json:"error"`
	PausedUntil time.Time `json:"paused_until"`
}

func TestEndToEnd_lastSuccessSurvivesGitHubTroubleAndARestart(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		trouble   http.HandlerFunc
		wantPage  string
		wantError string
	}{
		{name: "Error no answer", trouble: hangUp, wantPage: syncFailed, wantError: "couldn't reach GitHub"},
		{
			name: "Error token rejected", trouble: refuse(http.StatusUnauthorized, 4999, badCredentials),
			wantPage: syncFailed, wantError: badCredentials,
		},
		{
			name: "Error missing permission", trouble: refusePermission,
			wantPage: syncFailed, wantError: missingPermission,
		},
		{name: "Success primary limit pauses", trouble: refusePrimaryLimit, wantPage: syncPaused},
		{name: "Success secondary limit with a retry time pauses", trouble: refuseUntilRetryAfter, wantPage: syncPaused},
		{name: "Success secondary limit with only a message pauses", trouble: refuseSecondaryLimit, wantPage: syncPaused},
		{name: "Success too many requests pauses", trouble: refuseTooMany, wantPage: syncPaused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			github, databasePath := newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t)
			started := time.Now().Unix()
			server := startTeampulse(t, github, databasePath)
			server.waitForText(t, "/sync", "Synced")

			success := server.listLastSuccesses(t)
			require.Len(t, success, 1)
			assert.GreaterOrEqual(t, success[0], started)
			assert.LessOrEqual(t, success[0], time.Now().Unix())

			assertInTrouble := func() {
				server.waitForText(t, "/", c.wantPage)

				status := callTool[syncStatusReply](t, server, "get_sync_status", nil)
				assert.Equal(t, c.wantPage == syncPaused, !status.PausedUntil.IsZero(), "paused_until of the MCP tool")
				assert.Equal(t, c.wantError == "", status.Error == "", "error of the MCP tool: %q", status.Error)
				assert.Contains(t, status.Error, c.wantError)

				server.assertHealthy(t)
				assert.Equal(t, success, server.listLastSuccesses(t))
			}

			waitForSecondAfter(t, success[0])
			github.breakWith(c.trouble)
			server.syncNow(t)
			assertInTrouble()

			server.stop(t)
			server = startTeampulse(t, github, databasePath)

			assertInTrouble()

			if c.wantPage == syncFailed {
				github.breakWith(nil)
				server.syncNow(t)
				server.waitForSuccessAfter(t, success[0])
			}
		})
	}
}

func TestEndToEnd_noSuccessIsClaimedOnANewDatabase(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		setting  string
		wantPage string
	}{
		{name: "Error GitHub unreachable", setting: "TEAMPULSE_GITHUB_ENDPOINT=" + refusingAddress, wantPage: syncFailed},
		{name: "Error token rejected", setting: "TEAMPULSE_GITHUB_TOKEN=another-token", wantPage: syncFailed},
		{name: "Success first sync still running", wantPage: "Syncing…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			github := newFakeGitHub(t)
			github.breakWith(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

			server := startTeampulse(t, github, newDatabasePath(t), c.setting)
			server.waitForText(t, "/sync", c.wantPage)

			server.assertHealthy(t)
			assert.Empty(t, server.listLastSuccesses(t))
		})
	}
}

func TestEndToEnd_upgradedDatabaseHasNoSuccessUntilTheNextSync(t *testing.T) {
	t.Parallel()

	github, databasePath := newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t)
	restoreDatabase(t, databasePath, "schema_4.sql")
	github.breakWith(hangUp)

	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", syncFailed)
	server.assertHealthy(t)
	assert.Empty(t, server.listLastSuccesses(t))

	github.breakWith(nil)
	server.syncNow(t)
	server.waitForSuccessAfter(t, 0)
}

// TestEndToEnd_missingPermissionOnlyForTheRestOfATimeline lets the search
// succeed, so the scope itself is synced when GitHub refuses the token.
func TestEndToEnd_missingPermissionOnlyForTheRestOfATimeline(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, newLongPullRequest(timelineNumber, 150))
	github.breakTimelinesWith(func(string) http.HandlerFunc { return refusePermission })

	server := startTeampulse(t, github, newDatabasePath(t))
	server.waitForText(t, "/sync", syncFailed)
	assert.Contains(t, callTool[syncStatusReply](t, server, "get_sync_status", nil).Error, missingPermission)
	assert.Empty(t, server.listLastSuccesses(t))

	github.breakTimelinesWith(nil)
	server.syncNow(t)
	server.waitForSuccessAfter(t, 0)
}

func TestEndToEnd_unusableDatabase(t *testing.T) {
	t.Parallel()

	databasePath := newDatabasePath(t)
	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), databasePath)
	server.waitForText(t, "/sync", "Synced")
	server.assertHealthy(t)

	success := server.listLastSuccesses(t)
	require.Len(t, success, 1)

	movedPath := databasePath + ".moved"
	require.NoError(t, os.Rename(databasePath, movedPath))

	for _, path := range []string{"/healthz", "/metrics"} {
		status, body := server.probe(t, path)
		assert.Equal(t, http.StatusServiceUnavailable, status, path)
		assert.Equal(t, "database unavailable\n", body, path)
	}

	require.NoError(t, os.Rename(movedPath, databasePath))
	server.assertHealthy(t)
	assert.Equal(t, success, server.listLastSuccesses(t))
}

// inProcess answers the requests of a client without a network, which would
// keep the clock of a synctest bubble from moving.
type inProcess struct{ handler http.Handler }

func (p inProcess) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	p.handler.ServeHTTP(recorder, request)

	return recorder.Result(), nil
}

// TestPause_resumesWhenGitHubSaid runs the real client, collector and store
// on a fake clock.
func TestPause_resumesWhenGitHubSaid(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		refusal   http.HandlerFunc
		wantPause time.Duration
	}{
		{name: "Success primary limit", refusal: refusePrimaryLimit, wantPause: 40 * time.Minute},
		{name: "Success secondary limit with a retry time", refusal: refuseUntilRetryAfter, wantPause: 2 * time.Minute},
		{name: "Success secondary limit with only a message", refusal: refuseSecondaryLimit, wantPause: time.Minute},
		{name: "Success too many requests", refusal: refuseTooMany, wantPause: time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			databasePath := newDatabasePath(t)

			synctest.Test(t, func(t *testing.T) {
				database, err := store.Open(t.Context(), databasePath)
				require.NoError(t, err)

				defer func() { assert.NoError(t, database.Close()) }()

				fake := &fakeGitHub{pullRequests: orchardPullRequests()}
				client := github.NewClient(fakeToken, github.WithHTTPClient(&http.Client{Transport: inProcess{fake}}))
				syncer := collector.NewCollector(client, database, collector.FixedScope("org:"+fakeOwner))

				go syncer.Run(t.Context(), 24*time.Hour)

				synctest.Wait()

				assertLastSuccess := func(want time.Time) {
					lastSuccess, err := database.GetLastSuccessfulSync(t.Context())
					require.NoError(t, err)
					assert.Equal(t, want.Unix(), lastSuccess.Unix())
				}

				success := time.Now()
				assertLastSuccess(success)
				time.Sleep(time.Hour)

				fake.breakWith(c.refusal)
				syncer.Trigger()
				synctest.Wait()

				assert.NoError(t, syncer.Status().Err)
				assert.Equal(t, c.wantPause, time.Until(syncer.Status().PausedUntil))
				assertLastSuccess(success)

				fake.breakWith(nil)
				fake.takeQueries()
				time.Sleep(c.wantPause - time.Second)
				synctest.Wait()
				assert.Empty(t, fake.takeQueries(), "nothing is asked during the pause")
				assertLastSuccess(success)

				time.Sleep(time.Second)
				synctest.Wait()
				assert.NoError(t, syncer.Status().Err)
				assert.Zero(t, syncer.Status().PausedUntil)
				assertLastSuccess(time.Now())
			})
		})
	}
}
