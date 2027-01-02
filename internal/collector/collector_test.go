package collector

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestCollector_Sync(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	errGitHub := errors.New("github down")
	errScopes := errors.New("viewer lookup failed")
	pr := &model.PullRequest{ID: "PR_1"}
	acme := FixedScope("org:acme")
	multi := "repo:acme/api repo:acme/web"
	firstWeek := model.SyncedRange{From: now.Add(-10 * 24 * time.Hour), To: now.Add(-3 * 24 * time.Hour)}
	lastDays := model.SyncedRange{From: now.Add(-3 * 24 * time.Hour), To: now, IsCaughtUp: true}
	lastHour := model.SyncedRange{From: now.Add(-time.Hour - overlap), To: now, IsCaughtUp: true}

	cases := []struct {
		name    string
		scopes  ScopeResolver
		setup   func(source *MockSource, store *MockStore)
		want    int
		wantErr error
	}{
		{
			name:   "Success first sync reads history a week at a time",
			scopes: acme,
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
				store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(time.Time{}, nil)
				gomock.InOrder(
					source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", now.Add(-10*24*time.Hour), now.Add(-3*24*time.Hour)).
						Return([]*model.PullRequest{pr}, nil),
					store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{pr}).Return(nil),
					store.EXPECT().UpsertSyncedRange(gomock.Any(), "org:acme", firstWeek).Return(nil),
					source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", now.Add(-3*24*time.Hour), now).Return(nil, nil),
					store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Len(0)).Return(nil),
					store.EXPECT().UpsertSyncedRange(gomock.Any(), "org:acme", lastDays).Return(nil),
				)
			},
			want: 1,
		},
		{
			name:   "Success later sync resumes with an overlap",
			scopes: acme,
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
				store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(now.Add(-time.Hour), nil)
				source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", now.Add(-time.Hour-overlap), now).Return(nil, nil)
				store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Len(0)).Return(nil)
				store.EXPECT().UpsertSyncedRange(gomock.Any(), "org:acme", lastHour).Return(nil)
			},
		},
		{
			name:   "Error GitHub failure keeps the progress already stored",
			scopes: acme,
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(now.Add(-time.Hour), nil)
				source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", gomock.Any(), gomock.Any()).Return(nil, errGitHub)
			},
			wantErr: errGitHub,
		},
		{
			name: "Success every scope resumes from its own progress",
			scopes: func(context.Context) ([]string, error) {
				return []string{"user:me", multi}, nil
			},
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
				store.EXPECT().GetSyncedUntil(gomock.Any(), "user:me").Return(now.Add(-time.Hour), nil)
				store.EXPECT().GetSyncedUntil(gomock.Any(), multi).Return(time.Time{}, nil)
				gomock.InOrder(
					source.EXPECT().ListPullRequests(gomock.Any(), "user:me", now.Add(-time.Hour-overlap), now).
						Return([]*model.PullRequest{pr}, nil),
					store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{pr}).Return(nil),
					store.EXPECT().UpsertSyncedRange(gomock.Any(), "user:me", lastHour).Return(nil),
					source.EXPECT().
						ListPullRequests(gomock.Any(), multi, now.Add(-10*24*time.Hour), now.Add(-3*24*time.Hour)).
						Return([]*model.PullRequest{pr, pr}, nil),
					store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{pr, pr}).Return(nil),
					store.EXPECT().
						UpsertSyncedRange(gomock.Any(), multi, firstWeek).Return(nil),
					source.EXPECT().
						ListPullRequests(gomock.Any(), multi, now.Add(-3*24*time.Hour), now).Return(nil, nil),
					store.EXPECT().UpsertPullRequests(gomock.Any(), gomock.Len(0)).Return(nil),
					store.EXPECT().UpsertSyncedRange(gomock.Any(), multi, lastDays).Return(nil),
				)
			},
			want: 3,
		},
		{
			name: "Error scope listing fails before any sync",
			scopes: func(context.Context) ([]string, error) {
				return nil, errScopes
			},
			setup:   func(*MockSource, *MockStore) {},
			wantErr: errScopes,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			source, store := NewMockSource(ctrl), NewMockStore(ctrl)
			store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			c.setup(source, store)

			if c.wantErr == nil {
				store.EXPECT().UpsertLastSuccessfulSync(gomock.Any(), now).Return(nil)
			}

			collector := NewCollector(source, store, c.scopes,
				WithHistory(10*24*time.Hour), WithClock(func() time.Time { return now }))

			got, err := collector.Sync(context.Background())

			assert.ErrorIs(t, err, c.wantErr)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestCollector_Sync_missingReviewedCode(t *testing.T) {
	t.Parallel()

	resetAt := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	errGone := errors.New("repository deleted")
	errStore := errors.New("database locked")
	pr := &model.PullRequest{ID: "PR_1"}
	refs := []model.PullRequestRef{{Repo: "acme/gone", Number: 1}, {Repo: "acme/api", Number: 2}}

	cases := []struct {
		name    string
		setup   func(source *MockSource, store *MockStore)
		want    int
		wantErr error
	}{
		{
			name: "Success one pull request GitHub no longer has does not stop the others",
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(refs, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().UpsertUnreadPullRequest(gomock.Any(), refs[0]).Return(nil)
				source.EXPECT().GetPullRequest(gomock.Any(), "acme/gone", 1).Return(nil, errGone)
				source.EXPECT().GetPullRequest(gomock.Any(), "acme/api", 2).Return(pr, nil)
				store.EXPECT().UpsertPullRequests(gomock.Any(), []*model.PullRequest{pr}).Return(nil)
				store.EXPECT().DeleteUnreadPullRequest(gomock.Any(), refs[1]).Return(nil)
				store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
			},
			want: 1,
		},
		{
			name: "Error rate limit stops until GitHub's retry time",
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(refs, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().UpsertUnreadPullRequest(gomock.Any(), refs[0]).Return(nil)
				source.EXPECT().GetPullRequest(gomock.Any(), "acme/gone", 1).
					Return(nil, rateLimitedError{resetAt: resetAt})
			},
			wantErr: rateLimitedError{resetAt: resetAt},
		},
		{
			name: "Error refused token fails the sync",
			setup: func(source *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(refs, nil)
				store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
				store.EXPECT().UpsertUnreadPullRequest(gomock.Any(), refs[0]).Return(nil)
				source.EXPECT().GetPullRequest(gomock.Any(), "acme/gone", 1).Return(nil, tokenRefusedError{})
			},
			wantErr: tokenRefusedError{},
		},
		{
			name: "Error listing fails",
			setup: func(_ *MockSource, store *MockStore) {
				store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, errStore)
			},
			wantErr: errStore,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			source, store := NewMockSource(ctrl), NewMockStore(ctrl)
			store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			c.setup(source, store)

			if c.wantErr == nil {
				store.EXPECT().UpsertLastSuccessfulSync(gomock.Any(), gomock.Any()).Return(nil)
			}

			collector := NewCollector(source, store, func(context.Context) ([]string, error) { return nil, nil })

			got, err := collector.Sync(t.Context())

			assert.ErrorIs(t, err, c.wantErr)
			assert.Equal(t, c.want, got)
		})
	}
}

type rateLimitedError struct{ resetAt time.Time }

func (e rateLimitedError) Error() string { return "rate limited" }

func (e rateLimitedError) RetryAt() time.Time { return e.resetAt }

type tokenRefusedError struct{}

func (tokenRefusedError) Error() string { return "token refused" }

func (tokenRefusedError) IsTokenRefused() bool { return true }

func TestCollector_runOnce(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	resetAt := now.Add(40 * time.Minute)
	errGitHub := errors.New("github down")

	cases := []struct {
		name            string
		listErr         error
		wantPausedUntil time.Time
		wantErr         error
		wantWait        time.Duration
	}{
		{
			name: "Success rate limit pauses until GitHub's retry time", listErr: rateLimitedError{resetAt: resetAt},
			wantPausedUntil: resetAt, wantWait: 40 * time.Minute,
		},
		{
			name: "Error other failures wait for the next interval", listErr: errGitHub,
			wantErr: errGitHub, wantWait: time.Hour,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			source, store := NewMockSource(ctrl), NewMockStore(ctrl)
			store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			store.EXPECT().GetSyncedUntil(gomock.Any(), "org:acme").Return(now.Add(-time.Hour), nil)
			source.EXPECT().ListPullRequests(gomock.Any(), "org:acme", gomock.Any(), gomock.Any()).Return(nil, c.listErr)
			collector := NewCollector(source, store, FixedScope("org:acme"), WithClock(func() time.Time { return now }))

			collector.runOnce(context.Background())

			status := collector.Status()
			assert.Equal(t, c.wantPausedUntil, status.PausedUntil)
			assert.ErrorIs(t, status.Err, c.wantErr)
			assert.Equal(t, c.wantWait, collector.nextWait(time.Hour))
		})
	}
}
