package store

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	return store
}

func TestStore_UpsertPullRequests(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	created := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	open := &model.PullRequest{
		ID: "PR_1", Repo: "acme/api", Number: 1, Title: "Open", Author: "ann",
		State: model.PullRequestStateOpen, Checks: model.CheckStatePending, IsDraft: true,
		CreatedAt: created, UpdatedAt: created.AddDate(0, 0, -30),
		PendingReviewers: []string{"bob"},
		Events:           []model.Event{{At: created, Kind: model.EventKindCommit, Actor: "ann"}},
	}
	merged := &model.PullRequest{
		ID: "PR_2", Repo: "acme/api", Number: 2, Title: "Merged", Author: "bob",
		State: model.PullRequestStateMerged, Checks: model.CheckStateSuccess,
		CreatedAt: created, ReadyAt: created, MergedAt: created.Add(time.Hour), UpdatedAt: created.Add(time.Hour),
		Additions: 3, Deletions: 1, ChangedFiles: 1,
		Events: []model.Event{
			{
				At: created.Add(30 * time.Minute), Kind: model.EventKindReviewed,
				Actor: "ann", Subject: model.ReviewVerdictApproved, ReviewedCode: model.ReviewedCodeOutdated,
			},
			{At: created.Add(time.Hour), Kind: model.EventKindMerged, Actor: "bob"},
		},
	}
	old := &model.PullRequest{
		ID: "PR_3", Repo: "acme/api", Number: 3, Author: "cy", State: model.PullRequestStateClosed,
		CreatedAt: created.AddDate(0, -3, 0), UpdatedAt: created.AddDate(0, -3, 0),
	}
	store := openTestStore(t)
	require.NoError(t, store.UpsertPullRequests(ctx, []*model.PullRequest{open, merged, old}))
	open.PendingReviewers = nil
	comment := model.Event{At: created.Add(time.Minute), Kind: model.EventKindComment, Actor: "bob"}
	open.Events = append(open.Events, comment)
	require.NoError(t, store.UpsertPullRequests(ctx, []*model.PullRequest{open}))

	got, err := store.ListPullRequests(ctx, created.AddDate(0, 0, -7))

	require.NoError(t, err)
	assert.Equal(t, []*model.PullRequest{open, merged}, got)
}

func TestStore_UpdateOpenPullRequestChecks(t *testing.T) {
	t.Parallel()

	updated := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	newPullRequest := func(number int, state model.PullRequestState) *model.PullRequest {
		return &model.PullRequest{
			ID: fmt.Sprintf("PR_%d", number), Repo: "acme/api", Number: number, State: state,
			Checks: model.CheckStatePending, CreatedAt: updated, UpdatedAt: updated,
			Events: []model.Event{{At: updated, Kind: model.EventKindComment, Actor: "bob"}},
		}
	}
	open, other := newPullRequest(1, model.PullRequestStateOpen), newPullRequest(2, model.PullRequestStateOpen)
	merged, closed := newPullRequest(3, model.PullRequestStateMerged), newPullRequest(4, model.PullRequestStateClosed)
	prs := []*model.PullRequest{closed, other, merged, open}
	store := openTestStore(t)
	require.NoError(t, store.UpsertPullRequests(t.Context(), prs))

	ids, err := store.ListOpenPullRequestIDs(t.Context())
	require.NoError(t, err)
	require.NoError(t, store.UpdateOpenPullRequestChecks(t.Context(), map[string]model.CheckState{
		"PR_1": model.CheckStateSuccess, "PR_3": model.CheckStateFailure, "PR_4": model.CheckStateFailure,
		"PR_5": model.CheckStateFailure,
	}))

	got, err := store.ListPullRequests(t.Context(), time.Time{})

	require.NoError(t, err)
	assert.Equal(t, []string{"PR_1", "PR_2"}, ids)

	open.Checks = model.CheckStateSuccess
	assert.Equal(t, []*model.PullRequest{open, other, merged, closed}, got)
}

func TestStore_UnreadPullRequests(t *testing.T) {
	t.Parallel()

	created := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	newPullRequest := func(number, events int) *model.PullRequest {
		return &model.PullRequest{
			ID: fmt.Sprintf("PR_%d", number), Repo: "acme/api", Number: number, State: model.PullRequestStateOpen,
			CreatedAt: created, UpdatedAt: created,
			Events: slices.Repeat([]model.Event{{At: created, Kind: model.EventKindComment, Actor: "bob"}}, events),
		}
	}
	refTo := func(number int) model.PullRequestRef { return model.PullRequestRef{Repo: "acme/api", Number: number} }
	store := openTestStore(t)
	whole := newPullRequest(1, 3)
	require.NoError(t, store.UpsertPullRequests(t.Context(), []*model.PullRequest{whole}))

	cut, neverStored := newPullRequest(1, 2), newPullRequest(2, 2)
	cut.HasUnreadEvents, neverStored.HasUnreadEvents = true, true
	require.NoError(t, store.UpsertPullRequests(t.Context(), []*model.PullRequest{cut, neverStored}))
	require.NoError(t, store.UpsertUnreadPullRequest(t.Context(), refTo(3)))

	stored, err := store.ListPullRequests(t.Context(), time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []*model.PullRequest{whole}, stored, "a partial timeline is never stored")

	require.NoError(t, store.UpsertUnreadPullRequest(t.Context(), refTo(1)))

	unread, err := store.ListUnreadPullRequests(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.PullRequestRef{refTo(2), refTo(3), refTo(1)}, unread)

	require.NoError(t, store.UpsertPullRequests(t.Context(), []*model.PullRequest{whole}))
	require.NoError(t, store.DeleteUnreadPullRequest(t.Context(), refTo(3)))

	unread, err = store.ListUnreadPullRequests(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.PullRequestRef{refTo(2)}, unread)
}

func TestStore_SyncedRangeIsUnprovenOnceAVersionNotRecordingItSynced(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := openTestStore(t)
	at := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	proven := model.SyncedRange{From: at, To: at.Add(day), IsCaughtUp: true}
	next := model.SyncedRange{From: at.Add(100 * day), To: at.Add(101 * day), IsCaughtUp: true}

	require.NoError(t, store.UpsertSyncedRange(ctx, "org:acme", proven))
	before, err := store.ListSyncedRanges(ctx)
	require.NoError(t, err)

	_, err = store.conn.ExecContext(ctx, "UPDATE sync_states SET synced_until = ?", next.From.Unix())
	require.NoError(t, err)
	between, err := store.ListSyncedRanges(ctx)
	require.NoError(t, err)

	require.NoError(t, store.UpsertSyncedRange(ctx, "org:acme", next))
	after, err := store.ListSyncedRanges(ctx)
	require.NoError(t, err)

	assert.Equal(t, []model.SyncedRange{proven}, before)
	assert.Equal(t, []model.SyncedRange{{}}, between)
	assert.Equal(t, []model.SyncedRange{next}, after)
}

func TestStore_SyncedUntil(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t)
	until := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)

	never, err := store.GetSyncedUntil(ctx, "org:acme")
	require.NoError(t, err)
	require.NoError(t, store.UpsertSyncedRange(ctx, "org:acme", model.SyncedRange{From: until.Add(-time.Hour), To: until}))
	got, err := store.GetSyncedUntil(ctx, "org:acme")

	require.NoError(t, err)
	assert.True(t, never.IsZero())
	assert.Equal(t, until, got)
}
