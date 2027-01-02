package collector

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Luckystrike561/teampulse/internal/insight"
	"github.com/Luckystrike561/teampulse/internal/model"
	"github.com/Luckystrike561/teampulse/internal/store"
)

const (
	day   = 24 * time.Hour
	acme  = "org:acme"
	other = "repo:other/api"
)

// syncedTeam syncs scopes into a real database, over a clock its test moves.
// GitHub holds no pull request: having read nothing is what counts.
type syncedTeam struct {
	now     time.Time
	store   *store.Store
	path    string
	scopes  []string
	history time.Duration
	// readsLeft is how many searches succeed before GitHub goes down.
	readsLeft int
}

var errGitHubDown = errors.New("github down")

func newSyncedTeam(t *testing.T) *syncedTeam {
	t.Helper()

	team := &syncedTeam{
		now:       time.Date(2026, time.October, 20, 12, 0, 0, 123, time.UTC),
		path:      filepath.Join(t.TempDir(), "test.db"),
		scopes:    []string{acme},
		history:   defaultHistory,
		readsLeft: 1000,
	}
	team.open(t)
	t.Cleanup(func() { _ = team.store.Close() })

	return team
}

func (s *syncedTeam) open(t *testing.T) {
	t.Helper()

	opened, err := store.Open(t.Context(), s.path)
	require.NoError(t, err)

	s.store = opened
}

func (s *syncedTeam) restart(t *testing.T) {
	t.Helper()

	require.NoError(t, s.store.Close())
	s.open(t)
}

func (s *syncedTeam) sync(t *testing.T) error {
	t.Helper()

	source := NewMockSource(gomock.NewController(t))
	source.EXPECT().ListPullRequests(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, string, time.Time, time.Time) ([]*model.PullRequest, error) {
			if s.readsLeft == 0 {
				return nil, errGitHubDown
			}

			s.readsLeft--

			return nil, nil
		}).AnyTimes()

	_, err := NewCollector(source, s.store,
		func(context.Context) ([]string, error) { return s.scopes, nil },
		WithHistory(s.history), WithClock(func() time.Time { return s.now })).Sync(t.Context())

	return err
}

// listWindowsWithTrend lists which of the windows the pages offer have one.
func (s *syncedTeam) listWindowsWithTrend(t *testing.T) []int {
	t.Helper()

	ranges, err := s.store.ListSyncedRanges(t.Context())
	require.NoError(t, err)

	return slices.DeleteFunc([]int{7, 30, 90}, func(days int) bool {
		return !insight.CoversPreviousWindow(ranges, s.now.AddDate(0, 0, -days), s.now)
	})
}

func TestHistory_firstSyncWithDefaultHistoryDoesNotCoverThe90DayView(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	assert.Empty(t, team.listWindowsWithTrend(t), "before the first sync")

	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))
}

func TestHistory_trendsAppearOnceEnoughHistoryHasBuiltUp(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))

	for range 89 {
		team.now = team.now.Add(day)
		require.NoError(t, team.sync(t))
	}

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t), "179 days")

	team.now = team.now.Add(day)
	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30, 90}, team.listWindowsWithTrend(t), "180 days")
}

func TestHistory_overlapDoesNotMoveTheStart(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))
	before, err := team.store.ListSyncedRanges(t.Context())
	require.NoError(t, err)

	for range 3 {
		team.now = team.now.Add(5 * time.Minute)
		require.NoError(t, team.sync(t))
	}

	after, err := team.store.ListSyncedRanges(t.Context())
	require.NoError(t, err)
	assert.Equal(t, before[0].From, after[0].From)
	assert.Equal(t, team.now.Truncate(time.Second), after[0].To)
}

func TestHistory_startsAfterTheGapALongStopLeaves(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	team.history = 20 * day
	require.NoError(t, team.sync(t))

	team.now = team.now.Add(21 * day)
	assert.Empty(t, team.listWindowsWithTrend(t), "before the sync that follows the stop")
	require.NoError(t, team.sync(t))

	ranges, err := team.store.ListSyncedRanges(t.Context())
	require.NoError(t, err)
	assert.Equal(t, team.now.Add(-20*day).Truncate(time.Second), ranges[0].From)

	team.now = team.now.Add(39 * day)
	assert.NotContains(t, team.listWindowsWithTrend(t), 30, "59 days after the gap")
}

func TestHistory_shortStopKeepsTheStart(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))

	team.now = team.now.Add(89 * day)
	require.NoError(t, team.sync(t))
	team.now = team.now.Add(day)
	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30, 90}, team.listWindowsWithTrend(t))
}

func TestHistory_firstSyncStoppedHalfwayShowsNoTrend(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	team.readsLeft = 10

	require.ErrorIs(t, team.sync(t), errGitHubDown)
	assert.Empty(t, team.listWindowsWithTrend(t), "70 of 90 days read, the window before the last 30 days included")

	team.readsLeft = 1000
	require.NoError(t, team.sync(t))
	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t), "the weeks read before the stop still count")
}

func TestHistory_outageKeepsTrends(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))

	team.now = team.now.Add(2 * day)
	team.readsLeft = 0
	require.ErrorIs(t, team.sync(t), errGitHubDown)

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))
}

func TestHistory_longerHistoryDaysSetLaterClaimsNothingMore(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))

	team.history = 365 * day
	team.now = team.now.Add(time.Hour)
	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))
}

func TestHistory_trendsNeedEveryScope(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))

	team.scopes = []string{acme, other}
	team.now = team.now.Add(time.Hour)
	team.readsLeft = 1
	require.ErrorIs(t, team.sync(t), errGitHubDown)
	assert.Empty(t, team.listWindowsWithTrend(t), "the scope just discovered is not read yet")

	team.readsLeft = 1000
	require.NoError(t, team.sync(t))
	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))

	team.now = team.now.Add(90*day - time.Hour)
	require.NoError(t, team.sync(t))
	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t), "only the older scope covers 180 days")

	team.now = team.now.Add(time.Hour)
	require.NoError(t, team.sync(t))
	assert.Equal(t, []int{7, 30, 90}, team.listWindowsWithTrend(t))
}

func TestHistory_scopeNoLongerReachedStopsHidingTrends(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	team.scopes = []string{acme, other}
	team.readsLeft = 14

	require.ErrorIs(t, team.sync(t), errGitHubDown)
	require.Empty(t, team.listWindowsWithTrend(t))

	team.scopes = []string{acme}
	team.readsLeft = 1000
	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))
}

func TestHistory_scopeReachedAgainKeepsItsStart(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	team.scopes = []string{acme, other}
	require.NoError(t, team.sync(t))

	team.scopes = []string{acme}
	team.now = team.now.Add(day)
	require.NoError(t, team.sync(t))

	team.scopes = []string{acme, other}
	require.NoError(t, team.sync(t))

	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))
}

func TestHistory_restartKeepsTheScopesOfTheLatestSync(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))
	team.restart(t)
	assert.Equal(t, []int{7, 30}, team.listWindowsWithTrend(t))

	team.scopes = []string{acme, other}
	team.readsLeft = 1
	require.ErrorIs(t, team.sync(t), errGitHubDown)
	team.restart(t)

	assert.Empty(t, team.listWindowsWithTrend(t))
}

func TestHistory_databaseOfThePreviousVersionProvesOnlyWhatIsReadAfterTheUpgrade(t *testing.T) {
	t.Parallel()

	team := newSyncedTeam(t)
	require.NoError(t, team.sync(t))
	require.NoError(t, team.store.Close())

	conn, err := sql.Open("sqlite", "file:"+team.path)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(),
		"DROP TABLE last_successful_syncs; DROP TABLE scope_histories; PRAGMA user_version = 3;")
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	team.open(t)
	assert.Empty(t, team.listWindowsWithTrend(t), "before the first sync that follows the upgrade")

	upgraded := team.now

	for _, step := range []struct {
		days int
		want []int
	}{
		{days: 0, want: []int{}},
		{days: 13, want: []int{}},
		{days: 14, want: []int{7}},
		{days: 59, want: []int{7}},
		{days: 60, want: []int{7, 30}},
		{days: 120, want: []int{7, 30}},
		{days: 179, want: []int{7, 30}},
		{days: 180, want: []int{7, 30, 90}},
	} {
		team.now = upgraded.Add(time.Duration(step.days) * day)
		require.NoError(t, team.sync(t))
		assert.Equal(t, step.want, team.listWindowsWithTrend(t), "%d days after the upgrade", step.days)
	}
}
