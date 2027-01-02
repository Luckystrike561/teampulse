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
	firstMigration     = "migrations/0001_init.up.sql"
	labelsMigration    = "migrations/9001_add_labels.up.sql"
	milestoneMigration = "migrations/9002_add_milestone.up.sql"

	addLabels    = "ALTER TABLE pull_requests ADD COLUMN labels TEXT NOT NULL DEFAULT '';"
	addMilestone = "ALTER TABLE pull_requests ADD COLUMN milestone TEXT NOT NULL DEFAULT '';"
)

// onlyFirstMigration returns the migrations of the versions up to v0.1.1.
func onlyFirstMigration(t *testing.T) fstest.MapFS {
	t.Helper()

	first, err := fs.ReadFile(migrations, firstMigration)
	require.NoError(t, err)

	return fstest.MapFS{firstMigration: {Data: first}}
}

// migrationsWith returns every migration followed by added, by file name.
func migrationsWith(t *testing.T, added map[string]string) fstest.MapFS {
	t.Helper()

	files := fstest.MapFS{}

	names, err := fs.Glob(migrations, "migrations/*.up.sql")
	require.NoError(t, err)

	for _, name := range names {
		statements, err := fs.ReadFile(migrations, name)
		require.NoError(t, err)

		files[name] = &fstest.MapFile{Data: statements}
	}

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

// createV011Database restores a dump of a database v0.1.1 wrote.
func createV011Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/v0.1.1.sql")
	require.NoError(t, err)

	return restoreDatabase(t, string(dump))
}

// createSchema1Database restores a dump of a database the last version
// before the second migration wrote.
func createSchema1Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/schema_1.sql")
	require.NoError(t, err)

	return restoreDatabase(t, string(dump))
}

// restoreDatabase restores a dump in the WAL mode teampulse leaves its
// databases in.
func restoreDatabase(t *testing.T, dump string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "restored.db")
	conn, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), dump)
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
	files := migrationsWith(t, map[string]string{labelsMigration: addLabels})

	openAndClose(t, path, files)
	openAndClose(t, path, files)

	assert.Contains(t, listPullRequestColumns(t, path), "labels")
}

func TestOpen_AppliesEachMigrationOnceAcrossConcurrentStarts(t *testing.T) {
	t.Parallel()

	path := createV011Database(t)
	files := migrationsWith(t, map[string]string{labelsMigration: addLabels, milestoneMigration: addMilestone})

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

	openAndClose(t, path, onlyFirstMigration(t))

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

	store, err := openWithMigrations(ctx, path, migrationsWith(t, map[string]string{labelsMigration: addLabels}))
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
	openAndClose(t, path, migrations)
	before := listSchema(t, path)
	broken := migrationsWith(t, map[string]string{
		labelsMigration:    addLabels + "DELETE FROM sync_states; INSERT INTO missing VALUES (1);",
		milestoneMigration: addMilestone,
	})

	_, err := openWithMigrations(t.Context(), path, broken)

	require.ErrorContains(t, err, labelsMigration)
	assert.Equal(t, before, listSchema(t, path))
	assert.Equal(t, []string{"org:acme"}, listStrings(t, path, "SELECT scope FROM sync_states"))

	openAndClose(t, path, migrationsWith(t, map[string]string{
		labelsMigration:    addLabels,
		milestoneMigration: addMilestone,
	}))

	assert.Subset(t, listPullRequestColumns(t, path), []string{"labels", "milestone"})
}

// listStoredRows lists every row of the columns the first migration made.
func listStoredRows(t *testing.T, path string) []string {
	t.Helper()

	return listStrings(t, path, `
		SELECT concat_ws('|', 'pull_request', id, repo, number, title, url, author, state, checks, is_draft,
			additions, deletions, changed_files, created_at, ready_at, merged_at, closed_at, updated_at)
		FROM pull_requests
		UNION ALL SELECT concat_ws('|', 'event', pull_request_id, position, at, kind, actor, subject)
		FROM pull_request_events
		UNION ALL SELECT concat_ws('|', 'reviewer', pull_request_id, login) FROM pull_request_reviewers
		UNION ALL SELECT concat_ws('|', 'sync_state', scope, synced_until) FROM sync_states
		ORDER BY 1`)
}

func TestOpen_MigratesSchema1DatabaseWithoutLosingRows(t *testing.T) {
	t.Parallel()

	path := createSchema1Database(t)
	before := listStoredRows(t, path)
	require.Len(t, before, 13)

	openAndClose(t, path, migrations)

	assert.Equal(t, before, listStoredRows(t, path))
	assert.Equal(t, []string{"5"}, listStrings(t, path, "SELECT user_version FROM pragma_user_version"))
}

// createSchema2Database restores a dump of a database the last version
// before the third migration wrote: three open pull requests, the first one
// with only 100 of its 250 events, and a merged one.
func createSchema2Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/schema_2.sql")
	require.NoError(t, err)

	return restoreDatabase(t, string(dump))
}

func TestOpen_MigratesSchema2DatabaseWithoutLosingRows(t *testing.T) {
	t.Parallel()

	const reviewedCodes = "SELECT pull_request_id || position || reviewed_code FROM pull_request_events ORDER BY 1"

	path := createSchema2Database(t)
	before, codesBefore := listStoredRows(t, path), listStrings(t, path, reviewedCodes)
	require.Len(t, before, 4+205+1+1)

	openAndClose(t, path, migrations)
	openAndClose(t, path, migrations)

	assert.Equal(t, before, listStoredRows(t, path))
	assert.Equal(t, codesBefore, listStrings(t, path, reviewedCodes))
	assert.Equal(t, []string{"1", "2", "4"},
		listStrings(t, path, "SELECT number FROM unread_pull_requests ORDER BY position"),
		"only the open pull requests are read again")
}

// TestOpen_ReadsOpenPullRequestsAgainAfterADowngrade undoes the migrations
// from the third one on by hand, as someone going back to the version before
// it does.
func TestOpen_ReadsOpenPullRequestsAgainAfterADowngrade(t *testing.T) {
	t.Parallel()

	path := createSchema2Database(t)
	schema, rows := listSchema(t, path), listStoredRows(t, path)
	openAndClose(t, path, migrations)

	conn, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(),
		`DROP TABLE last_successful_syncs; DROP TABLE scope_histories; DROP TABLE unread_pull_requests;
		PRAGMA user_version = 2;`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	assert.Equal(t, schema, listSchema(t, path))
	assert.Equal(t, rows, listStoredRows(t, path))

	openAndClose(t, path, migrations)

	assert.Len(t, listStrings(t, path, "SELECT number FROM unread_pull_requests"), 3)
}

// createSchema3Database restores a dump of a database the last version
// before the fourth migration wrote: two scopes, an open pull request, a
// merged one and one still to read whole.
func createSchema3Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/schema_3.sql")
	require.NoError(t, err)

	return restoreDatabase(t, string(dump))
}

func listUnreadRows(t *testing.T, path string) []string {
	t.Helper()

	return listStrings(t, path, "SELECT concat_ws('|', position, repo, number) FROM unread_pull_requests ORDER BY 1")
}

func TestOpen_MigratesSchema3DatabaseWithoutLosingRowsOrClaimingHistory(t *testing.T) {
	t.Parallel()

	path := createSchema3Database(t)
	rows, unread := listStoredRows(t, path), listUnreadRows(t, path)
	require.Len(t, rows, 2+3+1+2)
	require.Len(t, unread, 1)

	openAndClose(t, path, migrations)
	openAndClose(t, path, migrations)

	assert.Equal(t, rows, listStoredRows(t, path))
	assert.Equal(t, unread, listUnreadRows(t, path))
	assert.Empty(t, listStrings(t, path, "SELECT scope FROM scope_histories"))
}

// TestOpen_ForgetsProvenHistoryAfterADowngrade undoes the migrations from the
// fourth one on by hand, as someone going back to the version before it does.
func TestOpen_ForgetsProvenHistoryAfterADowngrade(t *testing.T) {
	t.Parallel()

	path := createSchema3Database(t)
	schema, rows := listSchema(t, path), listStoredRows(t, path)
	openAndClose(t, path, migrations)

	conn, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(),
		"DROP TABLE last_successful_syncs; DROP TABLE scope_histories; PRAGMA user_version = 3;")
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	assert.Equal(t, schema, listSchema(t, path))
	assert.Equal(t, rows, listStoredRows(t, path))

	openAndClose(t, path, migrations)

	assert.Equal(t, rows, listStoredRows(t, path))
	assert.Empty(t, listStrings(t, path, "SELECT scope FROM scope_histories"))
}

// createSchema4Database restores a dump of a database the last version
// before the fifth migration wrote: the rows of schema 3, and the history of
// two scopes, one of them not caught up.
func createSchema4Database(t *testing.T) string {
	t.Helper()

	dump, err := os.ReadFile("testdata/schema_4.sql")
	require.NoError(t, err)

	return restoreDatabase(t, string(dump))
}

func listScopeHistoryRows(t *testing.T, path string) []string {
	t.Helper()

	return listStrings(t, path,
		"SELECT concat_ws('|', scope, since, until, is_caught_up, is_listed) FROM scope_histories ORDER BY 1")
}

// TestOpen_MigratesSchema4DatabaseAndBack also undoes the fifth migration by
// hand, as someone going back to the previous version does.
func TestOpen_MigratesSchema4DatabaseAndBack(t *testing.T) {
	t.Parallel()

	path := createSchema4Database(t)
	schema, rows := listSchema(t, path), listStoredRows(t, path)
	unread, histories := listUnreadRows(t, path), listScopeHistoryRows(t, path)
	require.Len(t, rows, 2+3+1+2)
	require.Len(t, unread, 1)
	require.Len(t, histories, 2)

	assertKeepsRows := func() {
		assert.Equal(t, rows, listStoredRows(t, path))
		assert.Equal(t, unread, listUnreadRows(t, path))
		assert.Equal(t, histories, listScopeHistoryRows(t, path))
	}

	openAndClose(t, path, migrations)
	openAndClose(t, path, migrations)

	assertKeepsRows()
	assert.Equal(t, []string{"5"}, listStrings(t, path, "SELECT user_version FROM pragma_user_version"))
	assert.Empty(t, listStrings(t, path, "SELECT finished_at FROM last_successful_syncs"), "no success is claimed")

	conn, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), "DROP TABLE last_successful_syncs; PRAGMA user_version = 4;")
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	assertKeepsRows()
	assert.Equal(t, schema, listSchema(t, path))

	openAndClose(t, path, migrations)

	assertKeepsRows()
}

func TestStore_ListOpenPullRequestsMissingReviewedCode(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store, err := Open(ctx, createSchema1Database(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	beforeSync, err := store.ListOpenPullRequestsMissingReviewedCode(ctx)
	require.NoError(t, err)

	prs, err := store.ListPullRequests(ctx, time.Time{})
	require.NoError(t, err)
	require.Len(t, prs, 3)
	require.Len(t, prs[0].Events, 2)

	prs[0].Events[1].ReviewedCode = model.ReviewedCodeCurrent
	require.NoError(t, store.UpsertPullRequests(ctx, prs[:1]))
	afterSync, err := store.ListOpenPullRequestsMissingReviewedCode(ctx)
	require.NoError(t, err)

	assert.Equal(t, []model.PullRequestRef{{Repo: "acme/api", Number: 1}}, beforeSync)
	assert.Empty(t, afterSync)
}

func TestOpen_PreviousVersionStillWorksAfterTheUpgrade(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	path := createSchema1Database(t)
	openAndClose(t, path, migrations)

	previous, err := openWithMigrations(ctx, path, onlyFirstMigration(t))
	require.NoError(t, err)
	_, err = previous.conn.ExecContext(ctx, `
		DELETE FROM pull_request_events WHERE pull_request_id = 'PR_2';
		INSERT INTO pull_request_events (pull_request_id, position, at, kind, actor, subject)
		VALUES ('PR_2', 0, 1791212400, 'reviewed', 'ann', 'APPROVED');`)
	require.NoError(t, err)
	require.NoError(t, previous.Close())

	upgraded, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = upgraded.Close() })

	refs, err := upgraded.ListOpenPullRequestsMissingReviewedCode(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PullRequestRef{{Repo: "acme/api", Number: 1}, {Repo: "acme/api", Number: 2}}, refs)
}
