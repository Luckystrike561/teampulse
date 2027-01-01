package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestServer_trendsNeedTheWholeWindowBefore(t *testing.T) {
	t.Parallel()

	merged := now.Add(-48 * time.Hour)
	store := storedPullRequests{{
		ID: "1", Repo: "acme/api", Number: 1, Title: "Add billing", Author: "ann",
		State: model.PullRequestStateMerged, CreatedAt: merged, ReadyAt: merged, MergedAt: merged, UpdatedAt: merged,
	}}
	pages := []struct {
		path      string
		trend     string
		noHistory string
	}{
		{path: "/", trend: "last 30 days, +1", noHistory: "last 30 days, not enough history to compare"},
		{
			path: "/contributors", trend: `title="change vs the window before">+1`,
			noHistory: "Not enough history to compare with the window before.",
		},
		{path: "/people/ann", trend: "+1 vs the window before", noHistory: "not enough history to compare"},
	}
	cases := []struct {
		name string
		days int
		want bool
	}{
		{name: "Success covered without activity", days: 60, want: true},
		{name: "Success one day short", days: 59},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			server := newTestServerOf(t, storeWithHistory{
				storedPullRequests: store,
				ranges:             []model.SyncedRange{{From: now.AddDate(0, 0, -c.days), To: now, IsCaughtUp: true}},
			})

			for _, page := range pages {
				response := requestFrom(t, server, page.path)
				require.Equal(t, http.StatusOK, response.Code)

				body := response.Body.String()
				assert.Equal(t, c.want, strings.Contains(body, page.trend), page.path)
				assert.Equal(t, !c.want, strings.Contains(body, page.noHistory), page.path)
			}
		})
	}
}

func TestServer_handlePerson_noChangeIsNotMissingHistory(t *testing.T) {
	t.Parallel()

	assert.Contains(t, get(t, "/people/bob"), "same as the window before")
	assert.NotContains(t, get(t, "/people/bob"), notEnoughHistory)
}
