package main

import (
	"database/sql"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/github"
	"github.com/Luckystrike561/teampulse/internal/model"
	"github.com/Luckystrike561/teampulse/internal/store"
)

const (
	timelineRepo   = fakeOwner + "/harvest"
	timelineNumber = 1

	countQuery    = "CountPullRequests"
	searchQuery   = "SearchPullRequests"
	getQuery      = "GetPullRequest"
	timelineQuery = "ListTimelineItems"
	checksQuery   = "ListPullRequestChecks"
)

// timelineFixture runs the real GitHub client, collector and store in the
// test process, on a clock the test moves between syncs.
type timelineFixture struct {
	github    *fakeGitHub
	database  *store.Store
	collector *collector.Collector
	now       atomic.Int64
}

func newTimelineFixture(t *testing.T, databasePath string, pullRequests ...*fakePullRequest) *timelineFixture {
	t.Helper()

	database, err := store.Open(t.Context(), databasePath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, database.Close()) })

	fixture := &timelineFixture{github: newFakeGitHub(t, pullRequests...), database: database}
	fixture.now.Store(time.Now().Unix())

	client := github.NewClient(fakeToken, github.WithEndpoint(fixture.github.server.URL))
	fixture.collector = collector.NewCollector(client, database, collector.FixedScope("org:"+fakeOwner),
		collector.WithHistory(24*time.Hour),
		collector.WithClock(func() time.Time { return time.Unix(fixture.now.Load(), 0) }))

	return fixture
}

func (f *timelineFixture) sync(t *testing.T) error {
	t.Helper()

	_, err := f.collector.Sync(t.Context())

	return err
}

// passHours moves the clock far enough for the next sync to search after
// every change made so far.
func (f *timelineFixture) passHours(hours int) {
	f.now.Add(int64(hours) * int64(time.Hour/time.Second))
}

func (f *timelineFixture) listStoredEvents(t *testing.T) map[int][]model.Event {
	t.Helper()

	prs, err := f.database.ListPullRequests(t.Context(), time.Time{})
	require.NoError(t, err)

	events := make(map[int][]model.Event, len(prs))
	for _, pr := range prs {
		events[pr.Number] = pr.Events
	}

	return events
}

// newLongPullRequest returns a pull request with one commit a minute, each
// by someone else.
func newLongPullRequest(number, items int) *fakePullRequest {
	updated := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	opened := updated.Add(-time.Duration(items) * time.Minute)
	pr := &fakePullRequest{
		number: number, repo: timelineRepo, title: fmt.Sprintf("Long %d", number), author: cy, checks: "SUCCESS",
		head: firstPush, openedAt: opened, updatedAt: updated,
	}

	for i := range items {
		pr.timeline = append(pr.timeline, commitBy(fmt.Sprintf("dev-%03d", i), opened.Add(time.Duration(i)*time.Minute)))
	}

	return pr
}

// eventsOf returns the events the timeline of newLongPullRequest stands for.
func eventsOf(pr *fakePullRequest) []model.Event {
	events := make([]model.Event, 0, len(pr.timeline))
	for i := range pr.timeline {
		events = append(events, model.Event{
			At: pr.openedAt.Add(time.Duration(i) * time.Minute), Kind: model.EventKindCommit,
			Actor: fmt.Sprintf("dev-%03d", i),
		})
	}

	return events
}

func badGateway(string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fictional outage", http.StatusBadGateway)
	}
}

// rateLimited refuses the query, and accepts the ones sent right after.
func rateLimited(string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusForbidden)
	}
}

func TestTimeline_everyItemIsStoredInOrder(t *testing.T) {
	t.Parallel()

	for _, items := range []int{100, 101, 250} {
		readers := map[string]func(*timelineFixture) error{
			"periodic sync": func(f *timelineFixture) error { return f.sync(t) },
			"webhook refresh": func(f *timelineFixture) error {
				return f.collector.Refresh(t.Context(), timelineRepo, timelineNumber)
			},
		}
		for reader, read := range readers {
			t.Run(fmt.Sprintf("Success %d items from a %s", items, reader), func(t *testing.T) {
				t.Parallel()

				pr := newLongPullRequest(timelineNumber, items)
				fixture := newTimelineFixture(t, newDatabasePath(t), pr)

				require.NoError(t, read(fixture))

				assert.Equal(t, map[int][]model.Event{timelineNumber: eventsOf(pr)}, fixture.listStoredEvents(t))
			})
		}
	}
}

func TestTimeline_upTo100ItemsCostNoExtraRequest(t *testing.T) {
	t.Parallel()

	fixture := newTimelineFixture(t, newDatabasePath(t), newLongPullRequest(timelineNumber, 100))

	require.NoError(t, fixture.sync(t))
	assert.Equal(t, []string{countQuery, searchQuery}, fixture.github.takeQueries())

	require.NoError(t, fixture.collector.Refresh(t.Context(), timelineRepo, timelineNumber))
	assert.Equal(t, []string{getQuery}, fixture.github.takeQueries())

	fixture.passHours(2)
	require.NoError(t, fixture.sync(t))
	assert.Equal(t, []string{countQuery, checksQuery}, fixture.github.takeQueries())
}

// TestTimeline_failedReadKeepsTheStoredOneUntilTheNextSync fails on the
// second page, from a sync and from a webhook refresh.
func TestTimeline_failedReadKeepsTheStoredOneUntilTheNextSync(t *testing.T) {
	t.Parallel()

	outages := map[string]func(string) http.HandlerFunc{"failure": badGateway, "rate limit": rateLimited}
	for outage, breakTimeline := range outages {
		for _, isWebhook := range []bool{false, true} {
			t.Run(fmt.Sprintf("Error %s, webhook %t", outage, isWebhook), func(t *testing.T) {
				t.Parallel()

				pr := newLongPullRequest(timelineNumber, 40)
				fixture := newTimelineFixture(t, newDatabasePath(t), pr)
				require.NoError(t, fixture.sync(t))

				before := fixture.listStoredEvents(t)
				require.Len(t, before[timelineNumber], 40)

				longer := newLongPullRequest(timelineNumber, 250)
				fixture.github.updatePullRequest(timelineNumber, func(pr *fakePullRequest) {
					pr.openedAt, pr.timeline = longer.openedAt, longer.timeline
				})
				fixture.github.breakTimelinesWith(breakTimeline)

				if isWebhook {
					require.Error(t, fixture.collector.Refresh(t.Context(), timelineRepo, timelineNumber))
				} else {
					fixture.passHours(1)

					err := fixture.sync(t)
					assert.Equal(t, outage == "rate limit", err != nil, "only a rate limit stops the sync: %v", err)
				}

				assert.Contains(t, fixture.github.takeQueries(), timelineQuery)
				assert.Equal(t, before, fixture.listStoredEvents(t))

				fixture.github.breakTimelinesWith(nil)
				fixture.passHours(2)
				require.NoError(t, fixture.sync(t))

				assert.Equal(t, map[int][]model.Event{timelineNumber: eventsOf(longer)}, fixture.listStoredEvents(t))
			})
		}
	}
}

func TestTimeline_oneAlwaysFailingDoesNotHoldTheOthers(t *testing.T) {
	t.Parallel()

	failing, long, short := newLongPullRequest(1, 250), newLongPullRequest(2, 250), newLongPullRequest(3, 5)
	fixture := newTimelineFixture(t, newDatabasePath(t), failing, long, short)
	fixture.github.breakTimelinesWith(func(id string) http.HandlerFunc {
		if id == failing.id() {
			return badGateway(id)
		}

		return nil
	})

	require.NoError(t, fixture.sync(t))

	want := map[int][]model.Event{2: eventsOf(long), 3: eventsOf(short)}
	assert.Equal(t, want, fixture.listStoredEvents(t))

	fixture.passHours(2)
	fixture.github.takeQueries()
	require.NoError(t, fixture.sync(t))

	assert.Equal(t, []string{countQuery, getQuery, timelineQuery, checksQuery}, fixture.github.takeQueries(),
		"the scope advanced, and only the failing pull request is read again")
}

// TestTimeline_pauseResumesWithTheNextPullRequest lets each sync read one
// long pull request before GitHub refuses the next one.
func TestTimeline_pauseResumesWithTheNextPullRequest(t *testing.T) {
	t.Parallel()

	first, second, third := newLongPullRequest(1, 150), newLongPullRequest(2, 150), newLongPullRequest(3, 150)
	fixture := newTimelineFixture(t, newDatabasePath(t), first, second, third)
	refused := []string{}

	for range 2 {
		pages := 0

		fixture.github.breakTimelinesWith(func(id string) http.HandlerFunc {
			if pages++; pages > 1 {
				refused = append(refused, id)

				return rateLimited(id)
			}

			return nil
		})
		require.ErrorIs(t, fixture.sync(t), github.ErrRateLimited)
		fixture.passHours(2)
	}

	assert.Equal(t, []string{second.id(), second.id()}, refused,
		"the second sync reads the third one first, then the one refused before")
	assert.Equal(t, map[int][]model.Event{1: eventsOf(first), 3: eventsOf(third)}, fixture.listStoredEvents(t))

	fixture.github.breakTimelinesWith(nil)
	require.NoError(t, fixture.sync(t))
	assert.Equal(t, eventsOf(second), fixture.listStoredEvents(t)[2])
}

// TestTimeline_cutByAnEarlierVersionIsCompletedOnce starts on a database
// the previous version wrote. It holds 100 of the 250 events of an open pull
// request, a short open one, a merged one, and an open one GitHub no longer
// has. Nothing changed on GitHub since.
func TestTimeline_cutByAnEarlierVersionIsCompletedOnce(t *testing.T) {
	t.Parallel()

	const (
		cutNumber    = 1
		shortNumber  = 2
		mergedNumber = 3
		goneNumber   = 4
	)

	databasePath := newDatabasePath(t)
	restoreDatabase(t, databasePath, "schema_2.sql")

	longAgo := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	cut, short := newLongPullRequest(cutNumber, 250), newLongPullRequest(shortNumber, 3)
	merged := newLongPullRequest(mergedNumber, 150)
	merged.mergedAt = longAgo

	for _, pr := range []*fakePullRequest{cut, short, merged} {
		moveTo(pr, longAgo)
	}

	fixture := newTimelineFixture(t, databasePath, cut, short, merged)
	before := fixture.listStoredEvents(t)
	require.Equal(t, eventsOf(cut)[:100], before[cutNumber])

	require.NoError(t, fixture.sync(t))

	after := fixture.listStoredEvents(t)
	assert.Equal(t, eventsOf(cut), after[cutNumber])
	assert.Equal(t, before[shortNumber], after[shortNumber])
	assert.Equal(t, before[mergedNumber], after[mergedNumber], "merged pull requests are not read again")
	assert.Equal(t, before[goneNumber], after[goneNumber])

	refetched := slices.Sorted(slices.Values(fixture.github.listRefetched()))
	assert.Equal(t, []int{cutNumber, shortNumber, goneNumber}, refetched)

	fixture.passHours(2)
	require.NoError(t, fixture.sync(t))
	assert.Len(t, fixture.github.listRefetched(), len(refetched)+1, "only the missing one is asked for again")
}

// moveTo gives pr the dates it has in a stored database.
func moveTo(pr *fakePullRequest, opened time.Time) {
	pr.openedAt, pr.updatedAt = opened, opened.Add(5*time.Hour)
	for i := range pr.timeline {
		pr.timeline[i] = commitBy(fmt.Sprintf("dev-%03d", i), opened.Add(time.Duration(i)*time.Minute))
	}
}

func TestEndToEnd_approvalIsTheLastOf250Items(t *testing.T) {
	t.Parallel()

	approvedAt := time.Now().UTC().Truncate(time.Second).Add(-48 * time.Hour)
	pr := newLongPullRequest(timelineNumber, 249)
	pr.title = "Approved at last"
	moveTo(pr, approvedAt.Add(-5*time.Hour))
	pr.timeline = append(pr.timeline, reviewBy(bob, approved, firstPush, approvedAt))

	server := startTeampulse(t, newFakeGitHub(t, pr), newDatabasePath(t))
	server.waitForText(t, "/sync", "Synced")

	assert.Contains(t, server.getText(t.Context(), t, "/"),
		"Approved at last fictional-orchard/ harvest #1 by "+cy+" waiting on "+cy+" approved, not merged")
	assert.Equal(t, []stuckPullRequest{newStuckReply(timelineNumber, stuckBlockerReply{
		Reason: "approved, not merged", WaitingOn: []string{cy}, Since: approvedAt,
	})}, server.listStuckPullRequests(t))
}

// restoreDatabase restores a dump a previous version wrote.
func restoreDatabase(t *testing.T, databasePath, dumpName string) {
	t.Helper()

	dump, err := fs.ReadFile(os.DirFS("../../internal/store/testdata"), dumpName)
	require.NoError(t, err)

	conn, err := sql.Open("sqlite", "file:"+databasePath)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), string(dump))
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}
