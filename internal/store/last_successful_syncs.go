package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Luckystrike561/teampulse/internal/store/db"
)

// GetLastSuccessfulSync returns when the last sync that completed for every
// scope finished, the zero time when none did. It reads the database file
// anew, so it fails when that file can no longer be used.
func (s *Store) GetLastSuccessfulSync(ctx context.Context) (time.Time, error) {
	finishedAt, err := db.New(s.reopened).GetLastSuccessfulSync(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}

	if err != nil {
		return time.Time{}, err
	}

	return timeOf(finishedAt), nil
}

// UpsertLastSuccessfulSync records that a sync completed for every scope at
// finishedAt.
func (s *Store) UpsertLastSuccessfulSync(ctx context.Context, finishedAt time.Time) error {
	return s.queries.UpsertLastSuccessfulSync(ctx, unixOf(finishedAt))
}
