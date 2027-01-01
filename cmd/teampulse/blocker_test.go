package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ann = "fictional-ann"
	bob = "fictional-bob"
	cy  = "fictional-cy"

	firstPush  = "first-push"
	secondPush = "second-push"

	approved         = "APPROVED"
	changesRequested = "CHANGES_REQUESTED"
)

// TestEndToEnd_blocker follows each pull request from GitHub's reply to the
// answers of the pages and of the MCP tool. Cy is the author of all of them.
func TestEndToEnd_blocker(t *testing.T) {
	t.Parallel()

	opened := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -10)
	day := func(days int) time.Time { return opened.AddDate(0, 0, days) }
	waitingOnAuthor := func(since time.Time) stuckBlockerReply {
		return stuckBlockerReply{Reason: "changes requested, waiting on author", WaitingOn: []string{cy}, Since: since}
	}
	notRequested := func(since time.Time) stuckBlockerReply {
		return stuckBlockerReply{Reason: "review not requested", WaitingOn: []string{cy}, Since: since}
	}

	cases := []struct {
		name string
		pr   fakePullRequest
		want stuckBlockerReply
	}{
		{
			name: "Success same reviewer approves without a new commit",
			pr: fakePullRequest{head: firstPush, timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
				reviewBy(bob, approved, firstPush, day(4)),
			}},
			want: stuckBlockerReply{Reason: "approved, not merged", WaitingOn: []string{cy}, Since: day(4)},
		},
		{
			name: "Success approval does not clear another reviewer's request",
			pr: fakePullRequest{head: firstPush, timeline: []jsonObject{
				reviewBy(ann, changesRequested, firstPush, day(2)),
				reviewBy(bob, approved, firstPush, day(4)),
			}},
			want: waitingOnAuthor(day(2)),
		},
		{
			name: "Success comment review does not clear the request",
			pr: fakePullRequest{head: firstPush, timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
				reviewBy(bob, "COMMENTED", firstPush, day(4)),
			}},
			want: waitingOnAuthor(day(2)),
		},
		{
			name: "Success review requested again without a push",
			pr: fakePullRequest{head: firstPush, reviewers: []string{bob}, timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
				reviewRequestBy(cy, bob, day(4)),
			}},
			want: stuckBlockerReply{Reason: "waiting for review", WaitingOn: []string{bob}, Since: day(4)},
		},
		{
			name: "Success review requested again from only one of two reviewers",
			pr: fakePullRequest{head: firstPush, reviewers: []string{bob}, timeline: []jsonObject{
				reviewBy(ann, changesRequested, firstPush, day(2)),
				reviewBy(bob, changesRequested, firstPush, day(3)),
				reviewRequestBy(cy, bob, day(4)),
			}},
			want: waitingOnAuthor(day(2)),
		},
		{
			name: "Success change request dismissed",
			pr: fakePullRequest{head: firstPush, timeline: []jsonObject{
				reviewBy(bob, "DISMISSED", firstPush, day(2)),
			}},
			want: notRequested(opened),
		},
		{
			name: "Success amend or rebase keeping the old authored date",
			pr: fakePullRequest{head: "amended-push", timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
			}},
			want: notRequested(day(2)),
		},
		{
			name: "Success push of a commit made before the request",
			pr: fakePullRequest{head: secondPush, timeline: []jsonObject{
				commitBy(cy, day(1)),
				reviewBy(bob, changesRequested, firstPush, day(2)),
			}},
			want: notRequested(day(2)),
		},
		{
			name: "Success push by someone other than the author",
			pr: fakePullRequest{head: secondPush, timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
				commitBy(ann, day(3)),
			}},
			want: notRequested(day(3)),
		},
		{
			name: "Success unanswered change request",
			pr: fakePullRequest{head: firstPush, timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
			}},
			want: waitingOnAuthor(day(2)),
		},
		{
			name: "Success failing checks win over review state",
			pr: fakePullRequest{head: firstPush, checks: "FAILURE", timeline: []jsonObject{
				reviewBy(bob, changesRequested, firstPush, day(2)),
			}},
			want: stuckBlockerReply{Reason: "CI failing", WaitingOn: []string{cy}, Since: opened},
		},
	}

	pullRequests := make([]*fakePullRequest, 0, len(cases))

	for i, c := range cases {
		pr := c.pr
		pr.number = i + 1
		pr.repo = fakeOwner + "/harvest"
		pr.title = strings.TrimPrefix(c.name, "Success ")
		pr.author = cy
		pr.openedAt, pr.updatedAt = opened, day(8)
		pr.timeline = append([]jsonObject{commitBy(cy, opened)}, pr.timeline...)

		if pr.checks == "" {
			pr.checks = "SUCCESS"
		}

		pullRequests = append(pullRequests, &pr)
	}

	server := startTeampulse(t, newFakeGitHub(t, pullRequests...), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	blockers := map[int]stuckBlockerReply{}
	for _, stuck := range server.listStuckPullRequests(t) {
		blockers[stuck.PullRequest.Number] = stuck.Blocker
	}

	today := server.getText(t.Context(), t, "/")
	person := server.getText(t.Context(), t, "/people/"+cy)

	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			pr := pullRequests[i]

			assert.Equal(t, c.want, blockers[pr.number])
			assert.Contains(t, today, fmt.Sprintf("%s fictional-orchard/ harvest #%d by %s waiting on %s %s",
				pr.title, pr.number, cy, strings.Join(c.want.WaitingOn, " "), c.want.Reason))
			assert.Contains(t, person, fmt.Sprintf("%s fictional-orchard/harvest#%d %s",
				pr.title, pr.number, c.want.Reason))
		})
	}
}

// TestEndToEnd_blockerAfterUpgrade starts on a database the previous version
// wrote, where Bob asked Cy for changes. Cy has amended since.
func TestEndToEnd_blockerAfterUpgrade(t *testing.T) {
	t.Parallel()

	opened := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	requested := opened.Add(5 * time.Hour)
	github := newFakeGitHub(t, &fakePullRequest{
		number: 1, repo: "acme/api", title: "Changes requested", author: "cy", checks: "SUCCESS", head: "amended-push",
		openedAt: opened, updatedAt: opened.Add(8 * time.Hour),
		timeline: []jsonObject{commitBy("cy", opened), reviewBy("bob", changesRequested, firstPush, requested)},
	})
	github.breakWith(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fictional outage", http.StatusBadGateway)
	})

	databasePath := newDatabasePath(t)
	restorePreviousDatabase(t, databasePath)
	server := startTeampulse(t, github, databasePath)
	server.waitForText(t, "/sync", "Sync failed")

	row := "Changes requested acme/ api #1 by cy "
	assert.Contains(t, server.getText(t.Context(), t, "/"), row+"unknown")
	assert.Contains(t, server.listStuckPullRequests(t), newStuckReply(1, stuckBlockerReply{
		Reason: "unknown", WaitingOn: []string{}, Since: requested,
	}))

	github.breakWith(nil)

	status, _ := send(t, server.newPost(t, "/sync", ""))
	require.Equal(t, http.StatusOK, status)

	server.waitForText(t, "/", row+"waiting on cy review not requested")
	assert.Contains(t, server.listStuckPullRequests(t), newStuckReply(1, stuckBlockerReply{
		Reason: "review not requested", WaitingOn: []string{"cy"}, Since: requested,
	}))
}

func newStuckReply(number int, blocker stuckBlockerReply) stuckPullRequest {
	reply := stuckPullRequest{Blocker: blocker}
	reply.PullRequest.Number = number

	return reply
}

func restorePreviousDatabase(t *testing.T, databasePath string) {
	t.Helper()

	dump, err := os.ReadFile("../../internal/store/testdata/schema_1.sql")
	require.NoError(t, err)

	conn, err := sql.Open("sqlite", "file:"+databasePath)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), string(dump))
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}
