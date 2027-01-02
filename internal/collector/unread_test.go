package collector

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// TestCollector_olderReadKeepsWhatAWebhookStoredMeanwhile has a webhook
// refresh start and end while an older read of the same pull request runs.
func TestCollector_olderReadKeepsWhatAWebhookStoredMeanwhile(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	older := &model.PullRequest{ID: "PR_1", Title: "older"}
	newer := &model.PullRequest{ID: "PR_1", Title: "newer"}
	other := &model.PullRequest{ID: "PR_2"}

	cases := []struct {
		name string
		read func(t *testing.T, collector *Collector, source *MockSource, store *MockStore) error
	}{
		{
			name: "Success older search page",
			read: func(t *testing.T, collector *Collector, source *MockSource, store *MockStore) error {
				t.Helper()

				store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(now.Add(-time.Hour), nil)
				store.EXPECT().UpsertSyncedRange(gomock.Any(), "org:acme",
					model.SyncedRange{From: now.Add(-time.Hour - overlap), To: now, IsCaughtUp: true}).Return(nil)
				source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", gomock.Any(), now).
					DoAndReturn(func(ctx context.Context, _ string, _, _ time.Time) ([]*model.PullRequest, error) {
						return []*model.PullRequest{older, other}, collector.Refresh(ctx, "acme/api", 1)
					})
				source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 1).Return(newer, nil)
				store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{other}).Return(nil)

				synced, err := collector.Sync(t.Context())
				assert.Equal(t, 1, synced)

				return err
			},
		},
		{
			name: "Success older read of a long timeline",
			read: func(t *testing.T, collector *Collector, source *MockSource, store *MockStore) error {
				t.Helper()

				gomock.InOrder(
					source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 1).
						DoAndReturn(func(ctx context.Context, repo string, number int) (*model.PullRequest, error) {
							return older, collector.Refresh(ctx, repo, number)
						}),
					source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 1).Return(newer, nil),
				)
				store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Len(0)).Return(nil)

				return collector.Refresh(t.Context(), "acme/api", 1)
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			source, store := newChecksMocks(t, nil)
			store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{newer}).Return(nil)
			collector := NewCollector(source, store, FixedScope("org:acme"), WithClock(func() time.Time { return now }))

			assert.NoError(t, c.read(t, collector, source, store))
		})
	}
}

func TestCollector_Refresh_isRetriedAfterItsContextEnds(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	source, store := newChecksMocks(t, nil)
	source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 1).
		DoAndReturn(func(context.Context, string, int) (*model.PullRequest, error) {
			cancel()

			return nil, context.Canceled
		})
	store.EXPECT().UpsertUnreadPullRequest(gomock.Any(), model.PullRequestRef{Repo: "acme/api", Number: 1}).
		DoAndReturn(func(ctx context.Context, _ model.PullRequestRef) error { return ctx.Err() })

	err := NewCollector(source, store, noScope).Refresh(ctx, "acme/api", 1)

	require.ErrorIs(t, err, context.Canceled)
	assert.NotContains(t, err.Error(), "as unread")
}

// TestCollector_Sync_unread reads each pull request once, whichever lists
// name it.
func TestCollector_Sync_unread(t *testing.T) {
	t.Parallel()

	errGone := errors.New("repository deleted")
	gone := model.PullRequestRef{Repo: "acme/gone", Number: 1}
	renamed := model.PullRequestRef{Repo: "acme/old-name", Number: 2}
	reviewed := model.PullRequestRef{Repo: "acme/api", Number: 3}

	ctrl := gomock.NewController(t)
	source, store := NewMockSource(ctrl), NewMockStore(ctrl)
	store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	store.EXPECT().UpsertLastSuccessfulSync(gomock.Any(), gomock.Any()).Return(nil)
	store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return([]model.PullRequestRef{gone, renamed}, nil)
	store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).
		Return([]model.PullRequestRef{gone, reviewed}, nil)
	store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
	store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Len(1)).Return(nil).Times(2)
	gomock.InOrder(
		source.EXPECT().GetPullRequest(gomock.Any(), "acme/gone", 1).Return(nil, errGone),
		store.EXPECT().UpsertUnreadPullRequest(gomock.Any(), gone).Return(nil),
		source.EXPECT().GetPullRequest(gomock.Any(), "acme/old-name", 2).
			Return(&model.PullRequest{ID: "PR_2", Repo: "acme/new-name", Number: 2}, nil),
		store.EXPECT().DeleteUnreadPullRequest(gomock.Any(), renamed).Return(nil),
		source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 3).Return(&model.PullRequest{ID: "PR_3"}, nil),
		store.EXPECT().DeleteUnreadPullRequest(gomock.Any(), reviewed).Return(nil),
	)

	synced, err := NewCollector(source, store, noScope).Sync(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 2, synced)
}
