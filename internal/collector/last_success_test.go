package collector

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func (s *syncedTeam) getLastSuccess(t *testing.T) time.Time {
	t.Helper()

	lastSuccess, err := s.store.GetLastSuccessfulSync(t.Context())
	require.NoError(t, err)

	return lastSuccess
}

func TestLastSuccess_needsEveryScope(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	team.scopes = []string{acme, other}
	team.readsLeft = 13

	require.ErrorIs(t, team.sync(t), errGitHubDown)
	acmeUntil, err := team.store.GetSyncedUntil(t.Context(), acme)
	require.NoError(t, err)
	require.Equal(t, team.now.Truncate(time.Second), acmeUntil, "the first scope is synced")
	assert.Zero(t, team.getLastSuccess(t), "the second scope never was")

	team.readsLeft = 1000
	require.NoError(t, team.sync(t))

	succeeded := team.now.Truncate(time.Second)
	assert.Equal(t, succeeded, team.getLastSuccess(t))

	team.now = team.now.Add(time.Hour)
	team.readsLeft = 1
	require.ErrorIs(t, team.sync(t), errGitHubDown)
	assert.Equal(t, succeeded, team.getLastSuccess(t), "only the first scope synced again")

	team.restart(t)
	assert.Equal(t, succeeded, team.getLastSuccess(t))

	team.readsLeft = 1000
	require.NoError(t, team.sync(t))
	assert.Equal(t, team.now.Truncate(time.Second), team.getLastSuccess(t))
}

func TestLastSuccess_failureToRecordItFailsTheSync(t *testing.T) {
	t.Parallel()

	errStore := errors.New("disk full")
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	store.EXPECT().UpdateListedScopes(gomock.Any(), gomock.Any()).Return(nil)
	store.EXPECT().ListOpenPullRequestsMissingReviewedCode(gomock.Any()).Return(nil, nil)
	store.EXPECT().ListUnreadPullRequests(gomock.Any()).Return(nil, nil)
	store.EXPECT().ListOpenPullRequestIDs(gomock.Any()).Return(nil, nil)
	store.EXPECT().UpsertLastSuccessfulSync(gomock.Any(), gomock.Any()).Return(errStore)

	collector := NewCollector(NewMockSource(ctrl), store, noScope)
	collector.runOnce(t.Context())

	assert.ErrorIs(t, collector.Status().Err, errStore)
}
