package store

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

const (
	firstMigration  = "migrations/0001_init.up.sql"
	secondMigration = "migrations/0002_add_labels.up.sql"
	thirdMigration  = "migrations/0003_add_milestone.up.sql"

	addLabels    = "ALTER TABLE pull_requests ADD COLUMN labels TEXT NOT NULL DEFAULT '';"
	addMilestone = "ALTER TABLE pull_requests ADD COLUMN milestone TEXT NOT NULL DEFAULT '';"
)

// migrationsWith returns the first migration followed by added, by file name.
func migrationsWith(t *testing.T, added map[string]string) fstest.MapFS {
	t.Helper()

	first, err := fs.ReadFile(migrations, firstMigration)
	require.NoError(t, err)

	files := fstest.MapFS{firstMigration: {Data: first}}
	for name, statements := range added {
		files[name] = &fstest.MapFile{Data: []byte(statements)}
	}

	return files
}

func openAndClose(t *testing.T, path string, migrations fs.FS) {
	t.Helper()

	store, err := openWithMigrations(t.Context(), path, migrations)
	require.NoError(t, err)
	require.NoError(t, store.Close())
}

// createV011Database restores a dump of a database v0.1.1 wrote, in the WAL
// mode v0.1.1 left it in.
func createV011Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/v0.1.1.sql")
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "v0.1.1.db")
	conn, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), string(dump))
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	return path
}

// listSchema lists the definition of every table and index in the database
// at path, without migrating it.
func listSchema(t *testing.T, path string) []string {
	t.Helper()

	return listStrings(t, path, "SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_master ORDER BY 1")
}

func listPullRequestColumns(t *testing.T, path string) []string {
	t.Helper()

	return listStrings(t, path, "SELECT name FROM pragma_table_info('pull_requests')")
}

func listStrings(t *testing.T, path, query string) []string {
	t.Helper()

	conn, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)

	defer func() { require.NoError(t, conn.Close()) }()

	rows, err := conn.QueryContext(t.Context(), query)
	require.NoError(t, err)

	defer func() { require.NoError(t, rows.Close()) }()

	var values []string

	for rows.Next() {
		var value string
		require.NoError(t, rows.Scan(&value))
		values = append(values, value)
	}

	require.NoError(t, rows.Err())

	return values
}

func TestMigrations_AreNumberedFromOneWithoutGaps(t *testing.T) {
	t.Parallel()

	files, err := os.ReadDir("migrations")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for i, file := range files {
		assert.Regexp(t, fmt.Sprintf(`^%04d_\w+\.up\.sql$`, i+1), file.Name())
	}
}

func TestOpen_AppliesEachMigrationOnce(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "test.db")
	files := migrationsWith(t, map[string]string{secondMigration: addLabels})

	openAndClose(t, path, files)
	openAndClose(t, path, files)

	assert.Contains(t, listPullRequestColumns(t, path), "labels")
}

func TestOpen_AppliesEachMigrationOnceAcrossConcurrentStarts(t *testing.T) {
	t.Parallel()

	path := createV011Database(t)
	files := migrationsWith(t, map[string]string{secondMigration: addLabels, thirdMigration: addMilestone})

	var starts sync.WaitGroup
	for range 4 {
		starts.Go(func() {
			store, err := openWithMigrations(t.Context(), path, files)
			if assert.NoError(t, err) {
				assert.NoError(t, store.Close())
			}
		})
	}

	starts.Wait()
}

func TestOpen_CreatesTheSchemaOfV011(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "test.db")

	openAndClose(t, path, migrationsWith(t, nil))

	assert.Equal(t, listSchema(t, createV011Database(t)), listSchema(t, path))
}

func TestOpen_MigratesV011Database(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	created := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	merged := created.Add(time.Hour)
	want := []*model.PullRequest{
		{
			ID: "PR_1", Repo: "acme/api", Number: 1, Title: "Open",
			URL: "https://github.com/acme/api/pull/1", Author: "ann",
			State: model.PullRequestStateOpen, Checks: model.CheckStatePending,
			CreatedAt: created, ReadyAt: created, UpdatedAt: created,
			PendingReviewers: []string{"bob", "cy"},
			Events:           []model.Event{{At: created, Kind: model.EventKindCommit, Actor: "ann"}},
		},
		{
			ID: "PR_2", Repo: "acme/api", Number: 2, Title: "Merged",
			URL: "https://github.com/acme/api/pull/2", Author: "bob",
			State: model.PullRequestStateMerged, Checks: model.CheckStateSuccess,
			CreatedAt: created, ReadyAt: created, MergedAt: merged, ClosedAt: merged, UpdatedAt: merged,
			Additions: 3, Deletions: 1, ChangedFiles: 1,
			Events: []model.Event{
				{
					At: created.Add(30 * time.Minute), Kind: model.EventKindReviewed,
					Actor: "ann", Subject: model.ReviewVerdictApproved,
				},
				{At: merged, Kind: model.EventKindMerged, Actor: "bob"},
			},
		},
	}
	path := createV011Database(t)

	store, err := openWithMigrations(ctx, path, migrationsWith(t, map[string]string{secondMigration: addLabels}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	prs, err := store.ListPullRequests(ctx, created)
	require.NoError(t, err)
	syncedUntil, err := store.GetSyncedUntil(ctx, "org:acme")
	require.NoError(t, err)

	assert.Equal(t, want, prs)
	assert.Equal(t, created.Add(2*time.Hour), syncedUntil)
	assert.Contains(t, listPullRequestColumns(t, path), "labels")
}

func TestOpen_FailedMigration(t *testing.T) {
	t.Parallel()

	path := createV011Database(t)
	before := listSchema(t, path)
	broken := migrationsWith(t, map[string]string{
		secondMigration: addLabels + "DELETE FROM sync_states; INSERT INTO missing VALUES (1);",
		thirdMigration:  addMilestone,
	})

	_, err := openWithMigrations(t.Context(), path, broken)

	require.ErrorContains(t, err, secondMigration)
	assert.Equal(t, before, listSchema(t, path))
	assert.Equal(t, []string{"org:acme"}, listStrings(t, path, "SELECT scope FROM sync_states"))

	openAndClose(t, path, migrationsWith(t, map[string]string{
		secondMigration: addLabels,
		thirdMigration:  addMilestone,
	}))

	assert.Subset(t, listPullRequestColumns(t, path), []string{"labels", "milestone"})
}
