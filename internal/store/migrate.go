package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
)

//go:embed migrations/*.up.sql
var migrations embed.FS

// migrate applies the migrations conn does not have yet, in order. SQLite's
// user_version holds the number of the last one applied. Databases created
// by v0.1.1 or earlier hold 0, so they run the first migration again: it must
// keep creating only what is missing.
func migrate(ctx context.Context, conn *sql.DB, migrations fs.FS) error {
	files, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil {
		return err
	}

	for i, file := range files {
		statements, err := fs.ReadFile(migrations, file)
		if err != nil {
			return err
		}

		if err := applyMigration(ctx, conn, i+1, string(statements)); err != nil {
			return fmt.Errorf("couldn't apply migration %s: %w", file, err)
		}
	}

	return nil
}

func applyMigration(ctx context.Context, conn *sql.DB, number int, statements string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := applyMissingMigration(ctx, tx, number, statements); err != nil {
		return errors.Join(err, tx.Rollback())
	}

	return tx.Commit()
}

func applyMissingMigration(ctx context.Context, tx *sql.Tx, number int, statements string) error {
	var applied int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&applied); err != nil {
		return err
	}

	if number <= applied {
		return nil
	}

	if _, err := tx.ExecContext(ctx, statements); err != nil {
		return err
	}

	_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", number))

	return err
}
