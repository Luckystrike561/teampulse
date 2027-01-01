package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
	"github.com/Luckystrike561/teampulse/internal/store"
)

// TestEndToEnd_checksFinishWithoutUpdate changes only the CI status of
// pull requests, never their updated date, and sends no webhook delivery.
func TestEndToEnd_checksFinishWithoutUpdate(t *testing.T) {
	t.Parallel()

	const (
		day          = 24 * time.Hour
		mergedNumber = 90
		waiting      = "waiting for review"
		failing      = "CI failing"
	)

	recently := time.Now().Add(-3 * day)
	beforeHistory := time.Now().Add(-200 * day)
	cases := []struct {
		name        string
		updatedAt   time.Time
		before      string
		after       string
		want        model.CheckState
		wantBlocker string
	}{
		{
			name: "Success pending to passing", updatedAt: recently,
			before: "PENDING", after: "SUCCESS", want: model.CheckStateSuccess, wantBlocker: waiting,
		},
		{
			name: "Success pending to failing", updatedAt: recently,
			before: "PENDING", after: "FAILURE", want: model.CheckStateFailure, wantBlocker: failing,
		},
		{
			name: "Success failing to passing", updatedAt: recently,
			before: "FAILURE", after: "SUCCESS", want: model.CheckStateSuccess, wantBlocker: waiting,
		},
		{
			name: "Success passing to failing", updatedAt: recently,
			before: "SUCCESS", after: "FAILURE", want: model.CheckStateFailure, wantBlocker: failing,
		},
		{
			name: "Success stored and last updated before the sync history", updatedAt: beforeHistory,
			before: "SUCCESS", after: "FAILURE", want: model.CheckStateFailure, wantBlocker: failing,
		},
	}

	merged := &fakePullRequest{
		number: mergedNumber, repo: fakeOwner + "/harvest", title: "Merged", author: "cy", checks: "PENDING",
		openedAt: recently, updatedAt: recently, mergedAt: recently,
	}
	pullRequests := make([]*fakePullRequest, 0, len(cases)+1)
	pullRequests = append(pullRequests, merged)
	stored := []*model.PullRequest{}

	for i, c := range cases {
		pr := &fakePullRequest{
			number: i + 1, repo: fakeOwner + "/harvest", title: c.name, author: "cy", checks: c.before,
			reviewers: []string{"bob"}, openedAt: c.updatedAt, updatedAt: c.updatedAt,
			timeline: []jsonObject{reviewRequestBy("cy", "bob", c.updatedAt)},
		}
		pullRequests = append(pullRequests, pr)

		if c.updatedAt.Equal(beforeHistory) {
			stored = append(stored, &model.PullRequest{
				ID: pr.id(), Repo: pr.repo, Number: pr.number, Title: pr.title, Author: pr.author,
				State: model.PullRequestStateOpen, Checks: model.CheckStateSuccess,
				CreatedAt: c.updatedAt, ReadyAt: c.updatedAt, UpdatedAt: c.updatedAt,
				PendingReviewers: pr.reviewers,
			})
		}
	}

	databasePath := newDatabasePath(t)
	database, err := store.Open(t.Context(), databasePath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, database.Close()) })
	require.NoError(t, database.UpsertPullRequests(t.Context(), stored))

	github := newFakeGitHub(t, pullRequests...)
	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Synced")

	github.finishChecks(mergedNumber, "SUCCESS")

	want := map[int]model.CheckState{mergedNumber: model.CheckStatePending}

	for i, c := range cases {
		github.finishChecks(i+1, c.after)
		want[i+1] = c.want
	}

	status, _ := send(t, server.newPost(t, "/sync", ""))
	require.Equal(t, http.StatusOK, status)

	assert.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.Equal(collect, want, listStoredChecks(t.Context(), collect, database))
	}, waitTimeout/3, pollInterval)

	page := server.getText(t.Context(), t, "/")
	blockers := map[int]string{}

	for _, stuck := range server.listStuckPullRequests(t) {
		blockers[stuck.PullRequest.Number] = stuck.Blocker.Reason
	}

	checks := listStoredChecks(t.Context(), t, database)

	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			waitingOn := "bob"
			if c.wantBlocker == failing {
				waitingOn = "cy"
			}

			assert.Equal(t, c.want.String(), checks[i+1].String(), "stored status")
			assert.Equal(t, c.wantBlocker, blockers[i+1], "MCP tool")
			assert.Contains(t, page, fmt.Sprintf("%s fictional-orchard/ harvest #%d by cy waiting on %s %s",
				c.name, i+1, waitingOn, c.wantBlocker))
		})
	}

	assert.NotContains(t, github.listChecksRead(), merged.id(), "merged pull request read again")
	assert.Empty(t, github.listRefetched())
}

func listStoredChecks(ctx context.Context, t require.TestingT, database *store.Store) map[int]model.CheckState {
	prs, err := database.ListPullRequests(ctx, time.Time{})
	require.NoError(t, err)

	checks := make(map[int]model.CheckState, len(prs))
	for _, pr := range prs {
		checks[pr.Number] = pr.Checks
	}

	return checks
}
