package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_LastSuccessfulSync(t *testing.T) {
	t.Parallel()

	store := openTestStore(t)
	first := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	second := first.Add(15 * time.Minute)

	never, err := store.GetLastSuccessfulSync(t.Context())
	require.NoError(t, err)
	assert.Zero(t, never)

	for _, finishedAt := range []time.Time{first, second} {
		require.NoError(t, store.UpsertLastSuccessfulSync(t.Context(), finishedAt))

		got, err := store.GetLastSuccessfulSync(t.Context())
		require.NoError(t, err)
		assert.Equal(t, finishedAt, got)
	}
}

func TestStore_GetLastSuccessfulSync_unusableDatabase(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		damage  func(t *testing.T, store *Store, path string)
		wantErr string
	}{
		{
			name:    "Error closed",
			damage:  func(t *testing.T, store *Store, _ string) { t.Helper(); require.NoError(t, store.Close()) },
			wantErr: "database is closed",
		},
		{
			name:    "Error deleted",
			damage:  func(t *testing.T, _ *Store, path string) { t.Helper(); require.NoError(t, os.Remove(path)) },
			wantErr: "unable to open database file",
		},
		{
			name: "Error overwritten",
			damage: func(t *testing.T, store *Store, path string) {
				t.Helper()

				_, err := store.conn.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)")
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("garbage "), 4096), 0o600))
			},
			wantErr: "file is not a database",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "test.db")
			store, err := Open(t.Context(), path)
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })
			require.NoError(t, store.UpsertLastSuccessfulSync(t.Context(), time.Now()))

			_, err = store.GetLastSuccessfulSync(t.Context())
			require.NoError(t, err)

			c.damage(t, store, path)

			_, err = store.GetLastSuccessfulSync(t.Context())
			assert.ErrorContains(t, err, c.wantErr)
		})
	}
}

// TestStore_GetLastSuccessfulSync_duringALongWrite holds the connection the
// sync writes through, as storing many pull requests at once does.
func TestStore_GetLastSuccessfulSync_duringALongWrite(t *testing.T) {
	t.Parallel()

	store := openTestStore(t)
	finishedAt := time.Date(2026, time.October, 5, 9, 0, 0, 0, time.UTC)
	require.NoError(t, store.UpsertLastSuccessfulSync(t.Context(), finishedAt))

	write, err := store.conn.BeginTx(t.Context(), nil)
	require.NoError(t, err)

	defer func() { assert.NoError(t, write.Rollback()) }()

	_, err = write.ExecContext(t.Context(), "DELETE FROM last_successful_syncs")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	got, err := store.GetLastSuccessfulSync(ctx)

	require.NoError(t, err)
	assert.Equal(t, finishedAt, got)
}
