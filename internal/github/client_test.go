package github

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

const (
	permissionReply     = `{"message":"Resource not accessible by personal access token","status":"403"}`
	secondaryLimitReply = `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes."}`
)

func parseTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)

	return parsed
}

func TestClient_ListPullRequests(t *testing.T) {
	t.Parallel()

	var (
		queries []string
		counts  int
	)

	firstPage, err := os.ReadFile("testdata/search_first_page.json")
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))

		if strings.Contains(req.Query, "issueCount") {
			counts++

			_, _ = w.Write([]byte(`{"data":{"search":{"issueCount":30}}}`))

			return
		}

		assert.InDelta(t, searchPageSize, req.Variables["first"], 0)

		queries = append(queries, req.Variables["query"].(string))
		if req.Variables["after"] == nil {
			_, _ = w.Write(firstPage)

			return
		}

		assert.Equal(t, "c1", req.Variables["after"])

		_, _ = w.Write([]byte(`{"data":{"search":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}`))
	}))
	defer server.Close()

	client := NewClient("token", WithEndpoint(server.URL))

	prs, err := client.ListPullRequests(t.Context(), "org:acme",
		parseTime(t, "2026-10-01T00:00:00Z"), parseTime(t, "2026-10-08T00:00:00Z"))

	require.NoError(t, err)
	assert.Equal(t, 1, counts)
	assert.Equal(t, []string{
		"is:pr org:acme updated:2026-10-01T00:00:00Z..2026-10-08T00:00:00Z",
		"is:pr org:acme updated:2026-10-01T00:00:00Z..2026-10-08T00:00:00Z",
	}, queries)
	require.Len(t, prs, 1)
	assert.Equal(t, &model.PullRequest{
		ID: "PR_1", Repo: "acme/api", Number: 12, Title: "Add cache", URL: "https://github.com/acme/api/pull/12",
		Author: "ann", State: model.PullRequestStateOpen, Checks: model.CheckStateFailure,
		Additions: 40, Deletions: 2, ChangedFiles: 3,
		CreatedAt:        parseTime(t, "2026-10-05T09:00:00Z"),
		UpdatedAt:        parseTime(t, "2026-10-06T09:00:00Z"),
		ReadyAt:          parseTime(t, "2026-10-05T11:00:00Z"),
		PendingReviewers: []string{"bob", "backend"},
		Events: []model.Event{
			{At: parseTime(t, "2026-10-05T08:00:00Z"), Kind: model.EventKindCommit, Actor: "ann"},
			{At: parseTime(t, "2026-10-05T11:00:00Z"), Kind: model.EventKindReadyForReview, Actor: "ann"},
			{At: parseTime(t, "2026-10-05T11:00:00Z"), Kind: model.EventKindReviewRequested, Actor: "ann", Subject: "bob"},
			{
				At: parseTime(t, "2026-10-05T15:00:00Z"), Kind: model.EventKindReviewed,
				Actor: "copilot-pull-request-reviewer[bot]", Subject: model.ReviewVerdictCommented,
				ReviewedCode: model.ReviewedCodeCurrent,
			},
			{
				At: parseTime(t, "2026-10-05T15:00:00Z"), Kind: model.EventKindReviewComment,
				Actor: "copilot-pull-request-reviewer[bot]",
			},
		},
	}, prs[0])
}

func TestClient_GetPullRequest_reviews(t *testing.T) {
	t.Parallel()

	submitted := parseTime(t, "2026-10-05T15:00:00Z")

	cases := []struct {
		name   string
		review string
		want   model.Event
	}{
		{
			name:   "Success review of the head commit",
			review: `"state":"CHANGES_REQUESTED","commit":{"oid":"head"}`,
			want:   model.Event{Subject: model.ReviewVerdictChangesRequested, ReviewedCode: model.ReviewedCodeCurrent},
		},
		{
			name:   "Success review of a commit replaced since",
			review: `"state":"CHANGES_REQUESTED","commit":{"oid":"replaced"}`,
			want:   model.Event{Subject: model.ReviewVerdictChangesRequested, ReviewedCode: model.ReviewedCodeOutdated},
		},
		{
			name:   "Success review of a commit GitHub no longer has",
			review: `"state":"CHANGES_REQUESTED","commit":null`,
			want:   model.Event{Subject: model.ReviewVerdictChangesRequested, ReviewedCode: model.ReviewedCodeOutdated},
		},
		{
			name:   "Success dismissed review",
			review: `"state":"DISMISSED","commit":{"oid":"head"}`,
			want:   model.Event{Subject: model.ReviewVerdictDismissed, ReviewedCode: model.ReviewedCodeCurrent},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"headRefOid":"head","timelineItems":{"nodes":[
					{"__typename":"PullRequestReview","submittedAt":"2026-10-05T15:00:00Z",
					 "author":{"__typename":"User","login":"bob"},` + c.review + `}]}}}}}`))
			}))
			defer server.Close()

			pr, err := NewClient("token", WithEndpoint(server.URL)).GetPullRequest(t.Context(), "acme/api", 1)

			require.NoError(t, err)

			want := c.want
			want.Kind, want.At, want.Actor = model.EventKindReviewed, submitted, "bob"
			assert.Equal(t, []model.Event{want}, pr.Events)
		})
	}
}

func TestClient_ListPullRequests_errors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{
			name:    "Error secondary rate limit",
			status:  http.StatusForbidden,
			body:    secondaryLimitReply,
			wantErr: ErrRateLimited,
		},
		{
			name:    "Error GraphQL rate limit",
			status:  http.StatusOK,
			body:    `{"errors":[{"type":"RATE_LIMIT","code":"graphql_rate_limit","message":"API rate limit exceeded"}]}`,
			wantErr: ErrRateLimited,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer server.Close()

			client := NewClient("token", WithEndpoint(server.URL))
			_, err := client.ListPullRequests(t.Context(), "org:acme", time.Now(), time.Now())

			assert.ErrorIs(t, err, c.wantErr)
		})
	}
}

func TestClient_rateLimit(t *testing.T) {
	t.Parallel()

	resetAt := time.Now().Add(time.Hour).Truncate(time.Second)
	budget := func(remaining int) http.Header {
		return http.Header{
			"X-Ratelimit-Limit":     {"5000"},
			"X-Ratelimit-Remaining": {strconv.Itoa(remaining)},
			"X-Ratelimit-Reset":     {strconv.FormatInt(resetAt.Unix(), 10)},
		}
	}
	emptyCount := `{"data":{"search":{"issueCount":0}}}`

	cases := []struct {
		name           string
		header         http.Header
		status         int
		body           string
		reservePercent int
		wantCalls      int
		wantErr        error
		wantResetAt    time.Time
		wantIsReserve  bool
	}{
		{
			name: "Success above the reserve keeps querying", header: budget(3000), status: http.StatusOK,
			body: emptyCount, reservePercent: 50, wantCalls: 2,
		},
		{
			name: "Error below the reserve holds back until the reset", header: budget(1000), status: http.StatusOK,
			body: emptyCount, reservePercent: 50, wantCalls: 1,
			wantErr: ErrRateLimited, wantResetAt: resetAt, wantIsReserve: true,
		},
		{
			name: "Error spent budget waits for the reset", header: budget(0), status: http.StatusForbidden,
			wantCalls: 1, wantErr: ErrRateLimited, wantResetAt: resetAt,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			calls := 0

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++

				maps.Copy(w.Header(), c.header)

				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer server.Close()

			client := NewClient("token", WithEndpoint(server.URL), WithRateLimitReserve(c.reservePercent))
			_, _ = client.ListPullRequests(t.Context(), "org:acme", time.Now(), time.Now())

			_, err := client.ListPullRequests(t.Context(), "org:acme", time.Now(), time.Now())

			assert.ErrorIs(t, err, c.wantErr)
			assert.Equal(t, c.wantCalls, calls)

			var rateLimitErr *RateLimitError
			if c.wantErr != nil && assert.ErrorAs(t, err, &rateLimitErr) {
				assert.WithinDuration(t, c.wantResetAt, rateLimitErr.ResetAt, time.Second)
				assert.Equal(t, c.wantIsReserve, rateLimitErr.IsReserve)
			}
		})
	}
}

func TestClient_rateLimit_retryAfter(t *testing.T) {
	t.Parallel()

	calls := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++

		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	client := NewClient("token", WithEndpoint(server.URL))
	before := time.Now()
	_, first := client.ListPullRequests(t.Context(), "org:acme", before, before)

	_, err := client.ListPullRequests(t.Context(), "org:acme", before, before)

	assert.Equal(t, 1, calls, "the second query waits for Retry-After")
	assert.ErrorIs(t, first, ErrRateLimited)

	var rateLimitErr *RateLimitError
	require.ErrorAs(t, err, &rateLimitErr)
	assert.WithinDuration(t, before.Add(2*time.Minute), rateLimitErr.RetryAt(), 5*time.Second)
}

func TestClient_rateLimit_withoutRetryTime(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "Error secondary rate limit with points left", status: http.StatusForbidden, body: secondaryLimitReply},
		{name: "Error too many requests without a reason", status: http.StatusTooManyRequests},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			calls := 0

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++

				writePointsLeft(w.Header())
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer server.Close()

			client := NewClient("token", WithEndpoint(server.URL))
			before := time.Now()
			_, _ = client.ListPullRequests(t.Context(), "org:acme", before, before)

			_, err := client.ListPullRequests(t.Context(), "org:acme", before, before)

			assert.Equal(t, 1, calls, "the second query waits")

			var rateLimitErr *RateLimitError
			require.ErrorAs(t, err, &rateLimitErr)
			assert.WithinDuration(t, before.Add(time.Minute), rateLimitErr.RetryAt(), 5*time.Second)
		})
	}
}

// writePointsLeft sets the headers GitHub sends with every reply, refused or
// not, while the primary rate limit is far from spent.
func writePointsLeft(header http.Header) {
	header.Set("X-Ratelimit-Limit", "5000")
	header.Set("X-Ratelimit-Remaining", "4999")
	header.Set("X-Ratelimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
}

func TestClient_missingPermissionIsNotARateLimit(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		writeHeaders func(http.Header)
	}{
		{name: "Error with points left", writeHeaders: writePointsLeft},
		{name: "Error without rate limit headers", writeHeaders: func(http.Header) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			calls := 0

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++

				c.writeHeaders(w.Header())
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(permissionReply))
			}))
			defer server.Close()

			client := NewClient("token", WithEndpoint(server.URL))

			for range 2 {
				_, err := client.ListPullRequests(t.Context(), "org:acme", time.Now(), time.Now())

				assert.NotErrorIs(t, err, ErrRateLimited)
				assert.ErrorContains(t, err, "403 Forbidden")
				assert.ErrorContains(t, err, "Resource not accessible by personal access token")
			}

			assert.Equal(t, 2, calls, "the first refusal does not hold back the second query")
		})
	}
}

func TestClient_ListOpenPullRequestChecks(t *testing.T) {
	t.Parallel()

	ids := []string{"PR_1", "PR_2"}
	node := func(id, state, rollup string) string {
		return `{"id":"` + id + `","state":"` + state + `","commits":{"nodes":[
			{"commit":{"statusCheckRollup":` + rollup + `}}]}}`
	}
	passing := node("PR_2", "OPEN", `{"state":"SUCCESS"}`)

	cases := []struct {
		name    string
		body    string
		want    map[string]model.CheckState
		wantErr string
	}{
		{
			name: "Success open pull requests, with and without checks",
			body: `{"data":{"nodes":[` + node("PR_1", "OPEN", "null") + `,` + passing + `]}}`,
			want: map[string]model.CheckState{"PR_1": model.CheckStateUnspecified, "PR_2": model.CheckStateSuccess},
		},
		{
			name: "Success merged pull request left out",
			body: `{"data":{"nodes":[` + node("PR_1", "MERGED", `{"state":"SUCCESS"}`) + `,` + passing + `]}}`,
			want: map[string]model.CheckState{"PR_2": model.CheckStateSuccess},
		},
		{
			name: "Success closed pull request left out",
			body: `{"data":{"nodes":[` + node("PR_1", "CLOSED", `{"state":"SUCCESS"}`) + `,` + passing + `]}}`,
			want: map[string]model.CheckState{"PR_2": model.CheckStateSuccess},
		},
		{
			name: "Success pull request GitHub no longer returns does not hide the others",
			body: `{"data":{"nodes":[null,` + passing + `]},"errors":[{"type":"NOT_FOUND","path":["nodes",0],
				"message":"Could not resolve to a node with the global id of 'PR_1'."}]}`,
			want: map[string]model.CheckState{"PR_2": model.CheckStateSuccess},
		},
		{
			name: "Success checks the token cannot read are left out rather than cleared",
			body: `{"data":{"nodes":[` + node("PR_1", "OPEN", "null") + `,` + passing + `]},"errors":[{"type":"FORBIDDEN",
				"path":["nodes",0,"commits","nodes",0,"commit","statusCheckRollup"],"message":"not accessible"}]}`,
			want: map[string]model.CheckState{"PR_2": model.CheckStateSuccess},
		},
		{
			name: "Error the whole query fails",
			body: `{"errors":[{"type":"ARGUMENT_LIMIT","path":["nodes"],"message":"too many node ids"}]}`,

			wantErr: "couldn't query GitHub: too many node ids",
		},
		{
			name:    "Error rate limit",
			body:    `{"errors":[{"type":"RATE_LIMIT","message":"API rate limit exceeded"}]}`,
			wantErr: "rate limited by GitHub until ",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req graphqlRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				assert.Equal(t, []any{"PR_1", "PR_2"}, req.Variables["ids"])

				_, _ = w.Write([]byte(c.body))
			}))
			defer server.Close()

			got, err := NewClient("token", WithEndpoint(server.URL)).ListOpenPullRequestChecks(t.Context(), ids)

			if c.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, c.wantErr)
			}

			assert.Equal(t, c.want, got)
		})
	}
}

func TestClient_ListOpenPullRequestChecks_keepsReserve(t *testing.T) {
	t.Parallel()

	calls := 0
	resetAt := time.Now().Add(time.Hour).Truncate(time.Second)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++

		w.Header().Set("X-Ratelimit-Limit", "5000")
		w.Header().Set("X-Ratelimit-Remaining", "2499")
		w.Header().Set("X-Ratelimit-Reset", strconv.FormatInt(resetAt.Unix(), 10))
		_, _ = w.Write([]byte(`{"data":{"nodes":[null]}}`))
	}))
	defer server.Close()

	client := NewClient("token", WithEndpoint(server.URL), WithRateLimitReserve(50))
	_, err := client.ListOpenPullRequestChecks(t.Context(), []string{"PR_1"})
	require.NoError(t, err)

	_, err = client.ListOpenPullRequestChecks(t.Context(), []string{"PR_1"})

	var rateLimitErr *RateLimitError
	require.ErrorAs(t, err, &rateLimitErr)
	assert.True(t, rateLimitErr.IsReserve)
	assert.Equal(t, resetAt, rateLimitErr.RetryAt())
	assert.Equal(t, 1, calls)
}

func TestClient_ListViewerScopes(t *testing.T) {
	t.Parallel()

	var cursors []any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))

		cursors = append(cursors, req.Variables["after"])
		if req.Variables["after"] == nil {
			_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"me",
				"organizations":{"nodes":[{"login":"zeta"},{"login":"acme"}]},
				"repositories":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
					{"nameWithOwner":"me/own"},
					{"nameWithOwner":"acme/api"},
					{"nameWithOwner":"rcieri/tui"}]}}}}`))

			return
		}

		_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"me",
			"organizations":{"nodes":[{"login":"zeta"},{"login":"acme"}]},
			"repositories":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[
				{"nameWithOwner":"Zeta/web"},
				{"nameWithOwner":"alice/quoted"},
				{"nameWithOwner":"rcieri/tui"}]}}}}`))
	}))
	defer server.Close()

	client := NewClient("token", WithEndpoint(server.URL))

	scopes, err := client.ListViewerScopes(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []any{nil, "c1"}, cursors)
	assert.Equal(t, []string{
		"user:me", "org:acme", "org:zeta", "repo:alice/quoted", "repo:rcieri/tui",
	}, scopes)
}
