package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func parseTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)

	return parsed
}

func TestClient_ListPullRequests(t *testing.T) {
	t.Parallel()

	var queries []string

	firstPage, err := os.ReadFile("testdata/search_first_page.json")
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))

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
			},
			{
				At: parseTime(t, "2026-10-05T15:00:00Z"), Kind: model.EventKindReviewComment,
				Actor: "copilot-pull-request-reviewer[bot]",
			},
		},
	}, prs[0])
}

func TestClient_ListPullRequests_errors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "Error secondary rate limit", status: http.StatusForbidden, wantErr: ErrRateLimited},
		{
			name:    "Error GraphQL rate limit",
			status:  http.StatusOK,
			body:    `{"errors":[{"type":"RATE_LIMITED","message":"slow down"}]}`,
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
