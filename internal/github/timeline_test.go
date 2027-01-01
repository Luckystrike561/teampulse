package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestClient_GetPullRequest_timelinePages(t *testing.T) {
	t.Parallel()

	comment := func(id, login, at string) string {
		return `{"__typename":"IssueComment","id":"` + id + `","createdAt":"` + at + `",
			"author":{"__typename":"User","login":"` + login + `"}}`
	}
	timeline := func(pageInfo string, items ...string) string {
		return `"timelineItems":{"pageInfo":{` + pageInfo + `},"nodes":[` + strings.Join(items, ",") + `]}`
	}
	first := comment("IC_1", "ann", "2026-10-05T10:00:00Z")
	second := comment("IC_2", "bob", "2026-10-05T11:00:00Z")
	ready := `{"__typename":"ReadyForReviewEvent","id":"RFR_1","createdAt":"2026-10-05T09:00:00Z",
		"actor":{"__typename":"User","login":"ann"}}`
	last := `"hasNextPage":false,"endCursor":"c2"`

	cases := []struct {
		name       string
		page       string
		wantActors []string
		wantErr    string
	}{
		{
			name:       "Success events and ready date come from every page",
			page:       `{"data":{"node":{` + timeline(last, second, ready) + `}}}`,
			wantActors: []string{"ann", "ann", "bob"},
		},
		{
			name:       "Success item returned again by the second page is kept once",
			page:       `{"data":{"node":{` + timeline(last, first, second, ready) + `}}}`,
			wantActors: []string{"ann", "ann", "bob"},
		},
		{
			name:    "Error pull request gone before the second page",
			page:    `{"data":{"node":null}}`,
			wantErr: "couldn't read the whole timeline of acme/api#1: GitHub no longer returns the pull request",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req graphqlRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))

				if strings.Contains(req.Query, "query GetPullRequest(") {
					_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"id":"PR_1","isDraft":true,` +
						timeline(`"hasNextPage":true,"endCursor":"c1"`, first) + `}}}}`))

					return
				}

				assert.Equal(t, map[string]any{"id": "PR_1", "cursor": "c1"}, req.Variables)

				_, _ = w.Write([]byte(c.page))
			}))
			defer server.Close()

			pr, err := NewClient("token", WithEndpoint(server.URL)).GetPullRequest(t.Context(), "acme/api", 1)

			if c.wantErr != "" {
				require.EqualError(t, err, c.wantErr)
				assert.Nil(t, pr)

				return
			}

			require.NoError(t, err)

			actors := make([]string, 0, len(pr.Events))
			for _, event := range pr.Events {
				actors = append(actors, event.Actor)
			}

			assert.Equal(t, c.wantActors, actors)
			assert.Equal(t, model.EventKindReadyForReview, pr.Events[0].Kind)
			assert.Equal(t, parseTime(t, "2026-10-05T09:00:00Z"), pr.ReadyAt)
			assert.False(t, pr.HasUnreadEvents)
		})
	}
}
