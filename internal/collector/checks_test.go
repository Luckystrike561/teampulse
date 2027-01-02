package collector

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func noScope(context.Context) ([]string, error) { return nil, nil }

// idsFrom returns count pull request IDs in order, the first one numbered first.
func idsFrom(first, count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("PR_%03d", first+i)
	}

	return ids
}

func newChecksMocks(t *testing.T, openIDs []string) (*MockSource, *MockStore) {
	t.Helper()

	ctrl := gomock.NewController(t)
	source, store := NewMockSource(ctrl), NewMockStore(ctrl)
	store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	store.EXPECT().UpsertLastSuccessfulSync(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, nil).AnyTimes()
	store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil).AnyTimes()
	store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).DoAndReturn(func(context.Context) ([]string, error) {
		return append([]string{}, openIDs...), nil
	}).AnyTimes()

	return source, store
}

func TestCollector_Sync_checksSkipPullRequestsJustRead(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	source, store := newChecksMocks(t, []string{"PR_1", "PR_2"})
	store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(now.Add(-time.Hour), nil).Times(2)
	store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Any()).Return(nil).Times(2)
	store.EXPECT().UpsertSyncedRange(gomock.Any(), "org:acme",
		model.SyncedRange{From: now.Add(-time.Hour - overlap), To: now, IsCaughtUp: true}).Return(nil).Times(2)
	store.EXPECT().UpdateOpenPullRequestChecks(gomock.Any(), gomock.Any()).Return(nil).Times(2)
	gomock.InOrder(
		source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", gomock.Any(), now).
			Return([]*model.PullRequest{{ID: "PR_1"}}, nil),
		source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), []string{"PR_2"}).Return(nil, nil),
		source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", gomock.Any(), now).Return(nil, nil),
		source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), gomock.InAnyOrder([]string{"PR_1", "PR_2"})).
			Return(nil, nil),
	)
	collector := NewCollector(source, store, FixedScope("org:acme"), WithClock(func() time.Time { return now }))

	first, err := collector.Sync(t.Context())
	require.NoError(t, err)

	second, err := collector.Sync(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 1, first)
	assert.Equal(t, 0, second, "a refreshed check status is not a synced pull request")
}

func TestCollector_Sync_checksKeepWhatAWebhookStoredMeanwhile(t *testing.T) {
	t.Parallel()

	source, store := newChecksMocks(t, []string{"PR_1", "PR_2"})
	refreshed := &model.PullRequest{ID: "PR_1", Checks: model.CheckStateSuccess}
	source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 1).Return(refreshed, nil)
	store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{refreshed}).Return(nil)
	store.EXPECT().UpdateOpenPullRequestChecks(gomock.Any(),
		map[string]model.CheckState{"PR_2": model.CheckStateFailure}).Return(nil)

	collector := NewCollector(source, store, noScope)
	source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), []string{"PR_1", "PR_2"}).
		DoAndReturn(func(ctx context.Context, _ []string) (map[string]model.CheckState, error) {
			return map[string]model.CheckState{"PR_1": model.CheckStateFailure, "PR_2": model.CheckStateFailure},
				collector.Refresh(ctx, "acme/api", 1)
		})

	_, err := collector.Sync(t.Context())

	assert.NoError(t, err)
}

// TestCollector_Sync_checksReachEveryPullRequest stops a sync of 250 open
// pull requests at its second batch, then syncs again.
func TestCollector_Sync_checksReachEveryPullRequest(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	resetAt := now.Add(40 * time.Minute)
	errGitHub := errors.New("github down")
	firstBatch, secondBatch := idsFrom(0, 100), idsFrom(100, 100)
	lastBatch := append(idsFrom(200, 50), idsFrom(0, 50)...)

	cases := []struct {
		name            string
		stop            error
		retried         []string
		wantPausedUntil time.Time
		wantErr         error
	}{
		{
			name: "Success pause resumes at the batch it refused", stop: rateLimitedError{resetAt: resetAt},
			retried: secondBatch, wantPausedUntil: resetAt,
		},
		{
			name: "Error failing batch does not keep the next ones from being read", stop: errGitHub,
			retried: lastBatch, wantErr: errGitHub,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			source, store := newChecksMocks(t, idsFrom(0, 250))
			store.EXPECT().UpdateOpenPullRequestChecks(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			gomock.InOrder(
				source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), firstBatch).Return(nil, nil),
				source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), secondBatch).Return(nil, c.stop),
				source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), c.retried).Return(nil, nil),
				source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), gomock.Len(100)).Return(nil, nil),
				source.EXPECT().ListOpenPullRequestChecks(gomock.Any(), gomock.Len(50)).Return(nil, nil),
			)
			collector := NewCollector(source, store, noScope, WithClock(func() time.Time { return now }))

			collector.runOnce(t.Context())
			stopped := collector.Status()
			collector.runOnce(t.Context())

			assert.Equal(t, c.wantPausedUntil, stopped.PausedUntil)
			assert.ErrorIs(t, stopped.Err, c.wantErr)
			assert.NoError(t, collector.Status().Err)
			assert.Zero(t, collector.Status().PausedUntil)
		})
	}
}
