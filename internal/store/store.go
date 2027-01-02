// Package store persists pull requests in SQLite so pages are served
// without calling GitHub.
package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver

	"github.com/Luckystrike561/teampulse/internal/model"
	"github.com/Luckystrike561/teampulse/internal/store/db"
)

// Transactions take the write lock when they begin: one that reads before it
// writes would otherwise fail when another process wrote in between.
const connectionOptions = "?_txlock=immediate" +
	"&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"

// A missing database is an error when reopening it, not a reason to create
// an empty one.
const reopenOptions = "?mode=rw&_pragma=busy_timeout(1000)"

// Store reads and writes pull requests.
type Store struct {
	conn *sql.DB
	// reopened opens the database file again for every query. conn can't tell
	// whether the file is usable: it goes on answering from its cache once the
	// file is deleted or damaged, and one large write keeps it busy for seconds.
	reopened *sql.DB
	queries  *db.Queries
}

// Open opens the SQLite database at path, creating it when missing, and
// applies the migrations it does not have yet. The caller closes it.
func Open(ctx context.Context, path string) (*Store, error) {
	return openWithMigrations(ctx, path, migrations)
}

func openWithMigrations(ctx context.Context, path string, migrations fs.FS) (*Store, error) {
	conn, err := sql.Open("sqlite", "file:"+path+connectionOptions)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer at a time; a single connection turns
	// concurrent writes into a queue instead of SQLITE_BUSY failures.
	conn.SetMaxOpenConns(1)

	if err := migrate(ctx, conn, migrations); err != nil {
		return nil, errors.Join(err, conn.Close())
	}

	reopened, err := sql.Open("sqlite", "file:"+path+reopenOptions)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}

	reopened.SetMaxOpenConns(1)
	reopened.SetMaxIdleConns(0)

	return &Store{conn: conn, reopened: reopened, queries: db.New(conn)}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return errors.Join(s.reopened.Close(), s.conn.Close())
}

// UpsertPullRequests stores prs, replacing their timelines and reviewers,
// in one transaction. It leaves what it holds of those with HasUnreadEvents
// as is, and lists them as unread instead.
func (s *Store) UpsertPullRequests(ctx context.Context, prs []*model.PullRequest) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	queries := s.queries.WithTx(tx)
	for _, pr := range prs {
		if err := upsertPullRequest(ctx, queries, pr); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}

	return tx.Commit()
}

func upsertPullRequest(ctx context.Context, queries *db.Queries, pr *model.PullRequest) error {
	if pr.HasUnreadEvents {
		return queries.UpsertUnreadPullRequest(ctx,
			db.UpsertUnreadPullRequestParams{Repo: pr.Repo, Number: int64(pr.Number)})
	}

	err := queries.DeleteUnreadPullRequest(ctx,
		db.DeleteUnreadPullRequestParams{Repo: pr.Repo, Number: int64(pr.Number)})
	if err != nil {
		return err
	}

	if err := queries.UpsertPullRequest(ctx, pullRequestToParams(pr)); err != nil {
		return err
	}

	if err := queries.DeletePullRequestEvents(ctx, pr.ID); err != nil {
		return err
	}

	for position, event := range pr.Events {
		err := queries.CreatePullRequestEvent(ctx, db.CreatePullRequestEventParams{
			PullRequestID: pr.ID,
			Position:      int64(position),
			At:            unixOf(event.At),
			Kind:          event.Kind.String(),
			Actor:         event.Actor,
			Subject:       event.Subject,
			ReviewedCode:  event.ReviewedCode.String(),
		})
		if err != nil {
			return err
		}
	}

	if err := queries.DeletePullRequestReviewers(ctx, pr.ID); err != nil {
		return err
	}

	for _, login := range pr.PendingReviewers {
		err := queries.CreatePullRequestReviewer(ctx, db.CreatePullRequestReviewerParams{PullRequestID: pr.ID, Login: login})
		if err != nil {
			return err
		}
	}

	return nil
}

// ListPullRequests lists the pull requests updated since since, plus every
// open one, oldest first.
func (s *Store) ListPullRequests(ctx context.Context, since time.Time) ([]*model.PullRequest, error) {
	rows, err := s.queries.ListPullRequestsUpdatedSince(ctx, unixOf(since))
	if err != nil {
		return nil, err
	}

	events, err := s.queries.ListEventsOfPullRequestsUpdatedSince(ctx, unixOf(since))
	if err != nil {
		return nil, err
	}

	reviewers, err := s.queries.ListReviewersOfOpenPullRequests(ctx)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]*model.PullRequest, len(rows))

	prs := make([]*model.PullRequest, 0, len(rows))
	for _, row := range rows {
		pr := rowToPullRequest(row)
		byID[pr.ID] = pr
		prs = append(prs, pr)
	}

	for _, event := range events {
		if pr, ok := byID[event.PullRequestID]; ok {
			pr.Events = append(pr.Events, rowToEvent(event))
		}
	}

	for _, reviewer := range reviewers {
		if pr, ok := byID[reviewer.PullRequestID]; ok {
			pr.PendingReviewers = append(pr.PendingReviewers, reviewer.Login)
		}
	}

	return prs, nil
}

// ListOpenPullRequestsMissingReviewedCode lists the open pull requests a
// version that did not record ReviewedCode stored the reviews of.
func (s *Store) ListOpenPullRequestsMissingReviewedCode(ctx context.Context) ([]model.PullRequestRef, error) {
	rows, err := s.queries.ListOpenPullRequestsMissingReviewedCode(ctx)
	if err != nil {
		return nil, err
	}

	refs := make([]model.PullRequestRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, model.PullRequestRef{Repo: row.Repo, Number: int(row.Number)})
	}

	return refs, nil
}

// ListUnreadPullRequests lists the pull requests whose latest timeline is
// still to be read whole, the one listed for the longest time first.
func (s *Store) ListUnreadPullRequests(ctx context.Context) ([]model.PullRequestRef, error) {
	rows, err := s.queries.ListUnreadPullRequests(ctx)
	if err != nil {
		return nil, err
	}

	refs := make([]model.PullRequestRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, model.PullRequestRef{Repo: row.Repo, Number: int(row.Number)})
	}

	return refs, nil
}

// UpsertUnreadPullRequest lists ref as unread, after all the others even
// when it already was.
func (s *Store) UpsertUnreadPullRequest(ctx context.Context, ref model.PullRequestRef) error {
	return s.queries.UpsertUnreadPullRequest(ctx,
		db.UpsertUnreadPullRequestParams{Repo: ref.Repo, Number: int64(ref.Number)})
}

// DeleteUnreadPullRequest stops listing ref as unread.
func (s *Store) DeleteUnreadPullRequest(ctx context.Context, ref model.PullRequestRef) error {
	return s.queries.DeleteUnreadPullRequest(ctx,
		db.DeleteUnreadPullRequestParams{Repo: ref.Repo, Number: int64(ref.Number)})
}

// ListOpenPullRequestIDs lists the IDs of the open pull requests, sorted.
func (s *Store) ListOpenPullRequestIDs(ctx context.Context) ([]string, error) {
	return s.queries.ListOpenPullRequestIDs(ctx)
}

// UpdateOpenPullRequestChecks stores checks, the CI state by pull request
// ID, in one transaction. It leaves merged and closed pull requests as is.
func (s *Store) UpdateOpenPullRequestChecks(ctx context.Context, checks map[string]model.CheckState) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	queries := s.queries.WithTx(tx)
	for id, state := range checks {
		err := queries.UpdateOpenPullRequestChecks(ctx, db.UpdateOpenPullRequestChecksParams{Checks: state.String(), ID: id})
		if err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}

	return tx.Commit()
}

// GetSyncedUntil returns how far scope has been synced, the zero time when
// it never was.
func (s *Store) GetSyncedUntil(ctx context.Context, scope string) (time.Time, error) {
	state, err := s.queries.GetSyncState(ctx, scope)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}

	if err != nil {
		return time.Time{}, err
	}

	return timeOf(state.SyncedUntil), nil
}

func unixOf(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}

	return t.Unix()
}

func timeOf(unix int64) time.Time {
	if unix == 0 {
		return time.Time{}
	}

	return time.Unix(unix, 0).UTC()
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}

	return 0
}

func pullRequestToParams(pr *model.PullRequest) db.UpsertPullRequestParams {
	return db.UpsertPullRequestParams{
		ID:           pr.ID,
		Repo:         pr.Repo,
		Number:       int64(pr.Number),
		Title:        pr.Title,
		Url:          pr.URL,
		Author:       pr.Author,
		State:        pr.State.String(),
		Checks:       pr.Checks.String(),
		IsDraft:      boolToInt(pr.IsDraft),
		Additions:    int64(pr.Additions),
		Deletions:    int64(pr.Deletions),
		ChangedFiles: int64(pr.ChangedFiles),
		CreatedAt:    unixOf(pr.CreatedAt),
		ReadyAt:      unixOf(pr.ReadyAt),
		MergedAt:     unixOf(pr.MergedAt),
		ClosedAt:     unixOf(pr.ClosedAt),
		UpdatedAt:    unixOf(pr.UpdatedAt),
	}
}

func rowToPullRequest(row db.PullRequest) *model.PullRequest {
	return &model.PullRequest{
		ID:           row.ID,
		Repo:         row.Repo,
		Number:       int(row.Number),
		Title:        row.Title,
		URL:          row.Url,
		Author:       row.Author,
		State:        model.ParsePullRequestState(row.State),
		Checks:       model.ParseCheckState(row.Checks),
		IsDraft:      row.IsDraft != 0,
		Additions:    int(row.Additions),
		Deletions:    int(row.Deletions),
		ChangedFiles: int(row.ChangedFiles),
		CreatedAt:    timeOf(row.CreatedAt),
		ReadyAt:      timeOf(row.ReadyAt),
		MergedAt:     timeOf(row.MergedAt),
		ClosedAt:     timeOf(row.ClosedAt),
		UpdatedAt:    timeOf(row.UpdatedAt),
	}
}

func rowToEvent(row db.PullRequestEvent) model.Event {
	return model.Event{
		At:           timeOf(row.At),
		Kind:         model.ParseEventKind(row.Kind),
		Actor:        row.Actor,
		Subject:      row.Subject,
		ReviewedCode: model.ParseReviewedCode(row.ReviewedCode),
	}
}
