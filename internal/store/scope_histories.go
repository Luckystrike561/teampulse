package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
	"github.com/Luckystrike561/teampulse/internal/store/db"
)

// ListSyncedRanges lists, for each scope of the latest UpdateListedScopes,
// the time its pull requests are proven to be stored over. It is the zero
// range for a scope nothing is proven about.
func (s *Store) ListSyncedRanges(ctx context.Context) ([]model.SyncedRange, error) {
	rows, err := s.queries.ListListedScopeHistories(ctx)
	if err != nil {
		return nil, err
	}

	ranges := make([]model.SyncedRange, 0, len(rows))
	for _, row := range rows {
		ranges = append(ranges, rowToSyncedRange(db.GetScopeHistoryRow(row)))
	}

	return ranges, nil
}

// UpdateListedScopes records scopes as the ones to sync from now on. It
// keeps what is proven about the others, for when they are listed again.
func (s *Store) UpdateListedScopes(ctx context.Context, scopes []string) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	queries := s.queries.WithTx(tx)
	if err := queries.UpdateScopesAsUnlisted(ctx); err != nil {
		return errors.Join(err, tx.Rollback())
	}

	for _, scope := range scopes {
		if err := queries.UpsertListedScope(ctx, scope); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}

	return tx.Commit()
}

// UpsertSyncedRange records that scope has been synced over read. It extends
// the range proven before when read starts inside it, and replaces it when
// they leave a gap.
func (s *Store) UpsertSyncedRange(ctx context.Context, scope string, read model.SyncedRange) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := upsertSyncedRange(ctx, s.queries.WithTx(tx), scope, read); err != nil {
		return errors.Join(err, tx.Rollback())
	}

	return tx.Commit()
}

func upsertSyncedRange(ctx context.Context, queries *db.Queries, scope string, read model.SyncedRange) error {
	row, err := queries.GetScopeHistory(ctx, scope)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	from := read.From

	// The store keeps whole seconds, so a range starting right where the
	// proven one ends can look up to a second later.
	proven := rowToSyncedRange(row)
	if !proven.From.IsZero() && !from.Truncate(time.Second).After(proven.To) {
		from = proven.From
	}

	err = queries.UpsertSyncState(ctx, db.UpsertSyncStateParams{Scope: scope, SyncedUntil: unixOf(read.To)})
	if err != nil {
		return err
	}

	return queries.UpsertScopeHistory(ctx, db.UpsertScopeHistoryParams{
		Scope: scope, Since: unixOf(from), Until: unixOf(read.To), IsCaughtUp: boolToInt(read.IsCaughtUp),
	})
}

// rowToSyncedRange returns the zero range when the sync moved on without
// recording what it read: a version that does not know scope_histories ran
// on this database, and may have left a gap.
func rowToSyncedRange(row db.GetScopeHistoryRow) model.SyncedRange {
	if row.Until != row.SyncedUntil {
		return model.SyncedRange{}
	}

	return model.SyncedRange{From: timeOf(row.Since), To: timeOf(row.Until), IsCaughtUp: row.IsCaughtUp != 0}
}
