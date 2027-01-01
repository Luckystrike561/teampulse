package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// serveVariable makes the test binary run main instead of the tests, so
	// a test starts the real server as a process, race detector included.
	serveVariable = "TEAMPULSE_TEST_SERVE"

	webhookSecret = "fictional-webhook-secret"
	mcpToken      = "fictional-mcp-token"

	waitTimeout  = 30 * time.Second
	pollInterval = 20 * time.Millisecond

	stuckNumber      = 11
	stuckRow         = "Cache the harvest totals fictional-orchard/ harvest #11 by fictional-maple"
	stuckBlocker     = "waiting for review"
	unassignedNumber = 7
)

func TestMain(m *testing.M) {
	if os.Getenv(serveVariable) != "" {
		main()

		return
	}

	m.Run()
}

// orchardPullRequests are a pull request stuck for three days, one merged
// ten days ago and one opened today that nobody was asked to review.
func orchardPullRequests() []*fakePullRequest {
	const day = 24 * time.Hour

	now := time.Now()
	stuckSince := now.Add(-3*day - 30*time.Minute)
	merged := now.Add(-10 * day)
	opened := now.Add(-5 * time.Hour)

	return []*fakePullRequest{
		{
			number: stuckNumber, repo: fakeOwner + "/harvest", title: "Cache the harvest totals",
			author: "fictional-maple", checks: "SUCCESS", reviewers: []string{"fictional-birch"},
			openedAt: stuckSince, updatedAt: stuckSince,
			timeline: []jsonObject{
				commitBy("fictional-maple", stuckSince.Add(-time.Hour)),
				reviewRequestBy("fictional-maple", "fictional-birch", stuckSince),
			},
		},
		{
			number: 12, repo: fakeOwner + "/harvest", title: "Count windfall apples",
			author: "fictional-birch", checks: "SUCCESS", head: "windfall",
			openedAt: merged.Add(-day), updatedAt: merged, mergedAt: merged,
			timeline: []jsonObject{
				commitBy("fictional-birch", merged.Add(-day)),
				reviewBy("fictional-maple", "APPROVED", "windfall", merged.Add(-time.Hour)),
				mergeBy("fictional-birch", merged),
			},
		},
		{
			number: unassignedNumber, repo: fakeOwner + "/irrigation", title: "Close the valves at night",
			author: "fictional-cedar", checks: "SUCCESS", openedAt: opened, updatedAt: opened,
			timeline: []jsonObject{commitBy("fictional-cedar", opened)},
		},
	}
}

// assertShowsOrchard checks that the pages show every one of
// orchardPullRequests.
func assertShowsOrchard(t *testing.T, server *teampulseServer) {
	t.Helper()

	for path, texts := range map[string][]string{
		"/": {
			"Open pull requests 2 ", "Stuck 1 ", "Merged 1 ",
			stuckRow + " waiting on fictional-birch " + stuckBlocker + " 3d ",
		},
		"/contributors": {
			"1 fictional-birch 1 ", "2 fictional-cedar 0 ", "3 fictional-maple 0 ",
			"fictional-maple reviewed fictional-birch 1 review",
		},
		"/repos": {
			"harvest bus factor 1 ↗ Open 1 Merged 1 Stuck 1 ",
			"irrigation bus factor 1 ↗ Open 1 Merged 0 Stuck 0 ",
		},
		"/people/fictional-maple": {"Cache the harvest totals fictional-orchard/harvest#11 waiting for review"},
		"/people/fictional-birch": {"Count windfall apples fictional-orchard/harvest#12 merged"},
		"/people/fictional-cedar": {"Close the valves at night fictional-orchard/irrigation#7 review not requested"},
	} {
		page := server.getText(t.Context(), t, path)
		for _, text := range texts {
			assert.Contains(t, page, text, path)
		}
	}
}

func TestEndToEnd_firstSync(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	assertShowsOrchard(t, server)
}

func TestEndToEnd_stuckPullRequest(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t, orchardPullRequests()...), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	assert.Contains(t, server.getText(t.Context(), t, "/"),
		stuckRow+" waiting on fictional-birch "+stuckBlocker)

	stuck := server.listStuckPullRequests(t)
	require.Len(t, stuck, 1)
	assert.Equal(t, stuckNumber, stuck[0].PullRequest.Number)
	assert.Equal(t, stuckBlocker, stuck[0].Blocker.Reason)
	assert.Equal(t, []string{"fictional-birch"}, stuck[0].Blocker.WaitingOn)
}

func TestEndToEnd_syncNow(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	server := startTeampulse(t, github, newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	github.updatePullRequest(stuckNumber, func(pr *fakePullRequest) {
		pr.mergedAt = time.Now()
		pr.reviewers = nil
		pr.timeline = append(pr.timeline, mergeBy("fictional-maple", pr.mergedAt))
	})
	assertShowsOrchard(t, server)

	status, body := send(t, server.newPost(t, "/sync", ""))
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, textOf(body), "Syncing…")

	server.waitForText(t, "/", "Nothing is stuck.")
	assert.Contains(t, server.getText(t.Context(), t, "/"), "Merged 2 ")
	assert.Contains(t, server.getText(t.Context(), t, "/people/fictional-maple"),
		"Cache the harvest totals fictional-orchard/harvest#11 merged")
}

func TestEndToEnd_webhook(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	server := startTeampulse(t, github, newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	github.updatePullRequest(unassignedNumber, func(pr *fakePullRequest) { pr.title = "Open the valves" })
	github.updatePullRequest(stuckNumber, func(pr *fakePullRequest) { pr.checks = "FAILURE" })

	assert.Equal(t, http.StatusUnauthorized,
		server.deliverWebhook(t, "another-secret", fakeOwner+"/irrigation", unassignedNumber))
	assert.Equal(t, http.StatusAccepted,
		server.deliverWebhook(t, webhookSecret, fakeOwner+"/harvest", stuckNumber))

	server.waitForText(t, "/", stuckRow+" waiting on fictional-maple CI failing")
	assert.Contains(t, server.getText(t.Context(), t, "/people/fictional-cedar"), "Close the valves at night")
	assert.Equal(t, []int{stuckNumber}, github.listRefetched())
}

func TestEndToEnd_mcpToken(t *testing.T) {
	t.Parallel()

	server := startTeampulse(t, newFakeGitHub(t), newDatabasePath(t))
	newCall := func() *http.Request {
		call := server.newPost(t, "/mcp",
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_sync_status","arguments":{}}}`)
		call.Header.Set("Accept", "application/json, text/event-stream")

		return call
	}

	status, body := send(t, newCall())
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.NotContains(t, body, "is_running")

	call := newCall()
	call.Header.Set("Authorization", "Bearer "+mcpToken)

	status, body = send(t, call)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "is_running")
}

func TestEndToEnd_restart(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	databasePath := newDatabasePath(t)
	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Synced")
	server.stop(t)

	github.breakWith(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	server = startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Syncing…")

	assertShowsOrchard(t, server)
	assert.Contains(t, server.getText(t.Context(), t, "/sync"), "Syncing…", "the new sync completed too early")
}

func TestEndToEnd_githubError(t *testing.T) {
	t.Parallel()

	github := newFakeGitHub(t, orchardPullRequests()...)
	server := startTeampulse(t, github, newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	github.breakWith(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fictional outage", http.StatusBadGateway)
	})

	status, _ := send(t, server.newPost(t, "/sync", ""))
	require.Equal(t, http.StatusOK, status)

	server.waitForText(t, "/", "Sync failed")
	assertShowsOrchard(t, server)
}

// teampulseServer is a running teampulse process.
type teampulseServer struct {
	command *exec.Cmd
	exited  chan struct{}
	cancel  context.CancelFunc
	url     string
}

func newDatabasePath(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "teampulse.db")
}

// startTeampulse returns once the server answers, its first sync possibly
// still running. The server runs in an empty directory and sees only the
// settings below, then those of extraSettings, so nothing from the
// developer's machine reaches it. It stops with the test.
func startTeampulse(
	t *testing.T, github *fakeGitHub, databasePath string, extraSettings ...string,
) *teampulseServer {
	t.Helper()

	executable, err := os.Executable()
	require.NoError(t, err)

	directory := t.TempDir()
	require.NoError(t, os.Symlink(executable, filepath.Join(directory, "teampulse")))

	address := freeAddress(t)
	ctx, cancel := context.WithCancel(t.Context())
	command := exec.CommandContext(ctx, "./teampulse")
	command.Dir = directory

	command.Env = append([]string{
		serveVariable + "=1",
		"TEAMPULSE_GITHUB_TOKEN=" + fakeToken,
		"TEAMPULSE_GITHUB_ENDPOINT=" + github.server.URL,
		"TEAMPULSE_GITHUB_SCOPE=org:" + fakeOwner,
		"TEAMPULSE_SERVER_LISTEN_ADDRESS=" + address,
		"TEAMPULSE_SERVER_WEBHOOK_SECRET=" + webhookSecret,
		"TEAMPULSE_SERVER_MCP_TOKEN=" + mcpToken,
		"TEAMPULSE_DATABASE_PATH=" + databasePath,
	}, extraSettings...)
	command.Stderr = t.Output()
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.WaitDelay = waitTimeout

	require.NoError(t, command.Start())

	server := &teampulseServer{
		command: command, exited: make(chan struct{}), cancel: cancel, url: "http://" + address,
	}

	go func() {
		defer close(server.exited)

		_ = command.Wait() // stop checks the exit code, Wait also fails on the cancellation that stops the server
	}()

	t.Cleanup(func() { server.stop(t) })
	server.waitForText(t, "/sync", "Sync")

	return server
}

func freeAddress(t *testing.T) string {
	t.Helper()

	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	return listener.Addr().String()
}

// stop shuts the server down like a deployment does. Exit code 66 means the
// race detector found a race in it.
func (s *teampulseServer) stop(t *testing.T) {
	t.Helper()

	s.cancel()
	<-s.exited
	assert.Equal(t, 0, s.command.ProcessState.ExitCode(), "exit code of teampulse")
}

func (s *teampulseServer) newPost(t *testing.T, path, body string) *http.Request {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.url+path, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")

	return request
}

func send(t require.TestingT, request *http.Request) (int, string) {
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())

	return response.StatusCode, string(body)
}

// getText returns the text a reader of the page sees, on one line.
func (s *teampulseServer) getText(ctx context.Context, t require.TestingT, path string) string {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+path, nil)
	require.NoError(t, err)

	status, body := send(t, request)
	require.Equal(t, http.StatusOK, status, path)

	return textOf(body)
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

func textOf(page string) string {
	return strings.Join(strings.Fields(html.UnescapeString(htmlTag.ReplaceAllString(page, " "))), " ")
}

func (s *teampulseServer) waitForText(t *testing.T, path, want string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Contains(c, s.getText(t.Context(), c, path), want)
	}, waitTimeout, pollInterval)
}

// deliverWebhook tells the server a pull request changed, signed with
// secret, and returns the status it answers.
func (s *teampulseServer) deliverWebhook(t *testing.T, secret, repo string, number int) int {
	t.Helper()

	payload := fmt.Sprintf(`{"repository":{"full_name":%q},"pull_request":{"number":%d}}`, repo, number)
	signature := hmac.New(sha256.New, []byte(secret))
	signature.Write([]byte(payload))

	delivery := s.newPost(t, "/webhook", payload)
	delivery.Header.Set("X-Github-Event", "pull_request")
	delivery.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(signature.Sum(nil)))

	status, _ := send(t, delivery)

	return status
}

type stuckPullRequest struct {
	PullRequest struct {
		Number int `json:"number"`
	} `json:"pull_request"`
	Blocker stuckBlockerReply `json:"blocker"`
}

type stuckBlockerReply struct {
	Since     time.Time `json:"since"`
	Reason    string    `json:"reason"`
	WaitingOn []string  `json:"waiting_on"`
}

type mcpTokenTransport struct{}

func (mcpTokenTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+mcpToken)

	return http.DefaultTransport.RoundTrip(request)
}

func (s *teampulseServer) listStuckPullRequests(t *testing.T) []stuckPullRequest {
	t.Helper()

	return callTool[struct {
		PullRequests []stuckPullRequest `json:"pull_requests"`
	}](t, s, "list_stuck_pull_requests", nil).PullRequests
}

func callTool[T any](t *testing.T, server *teampulseServer, name string, arguments map[string]any) T {
	t.Helper()

	client := mcp.NewClient(&mcp.Implementation{Name: "end-to-end", Version: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   server.url + "/mcp",
		HTTPClient: &http.Client{Transport: mcpTokenTransport{}},
	}, nil)
	require.NoError(t, err)

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	require.NoError(t, err)
	require.NoError(t, session.Close())
	require.False(t, result.IsError, "content: %v", result.Content)

	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)

	var output T
	require.NoError(t, json.Unmarshal(raw, &output))

	return output
}
