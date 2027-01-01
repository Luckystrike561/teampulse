// Package collector keeps the store in step with GitHub: a periodic
// incremental sync plus single pull request refreshes driven by webhooks.
package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

//go:generate go tool mockgen -source=collector.go -destination=collector_mock.go -package=collector -write_package_comment=false

// Source fetches pull requests from GitHub.
type Source interface {
	ListPullRequests(ctx context.Context, scope string, from, to time.Time) ([]*model.PullRequest, error)
	GetPullRequest(ctx context.Context, repo string, number int) (*model.PullRequest, error)
}

// Store persists pull requests and how far the sync got.
type Store interface {
	ListOpenPullRequestsMissingReviewedCode(ctx context.Context) ([]model.PullRequestRef, error)
	UpsertPullRequests(ctx context.Context, prs []*model.PullRequest) error
	GetSyncedUntil(ctx context.Context, scope string) (time.Time, error)
	UpsertSyncedUntil(ctx context.Context, scope string, until time.Time) error
}

const (
	defaultHistory = 90 * 24 * time.Hour
	// chunk keeps every search under GitHub's cap of 1,000 results per query.
	defaultChunk = 7 * 24 * time.Hour
	// overlap re-reads the end of the previous sync, because GitHub's search
	// index lags behind updates by up to a few minutes.
	overlap = 15 * time.Minute
	// minPauseWait keeps Run from spinning when a pause ends as it is read.
	minPauseWait = time.Second
)

// retryLater is an error from a Source that asks to wait before querying
// GitHub again, such as a rate limit.
type retryLater interface {
	RetryAt() time.Time
}

// Status is the outcome of the latest sync.
type Status struct {
	FinishedAt time.Time
	// PausedUntil is when a sync stopped by GitHub's rate limit resumes, zero
	// when it was not stopped. The progress made before the pause is kept.
	PausedUntil time.Time
	Err         error
	Synced      int
	IsRunning   bool
}

// ScopeResolver lists the GitHub search scopes to sync, each one a set of
// search qualifiers such as "org:acme" or "repo:acme/api repo:acme/web".
type ScopeResolver func(ctx context.Context) ([]string, error)

// FixedScope returns a resolver that always yields the single configured
// scope, however many qualifiers it holds.
func FixedScope(scope string) ScopeResolver {
	return func(context.Context) ([]string, error) { return []string{scope}, nil }
}

// Collector syncs the pull requests of the search scopes a resolver lists
// into a store, each scope keeping its own sync progress.
type Collector struct {
	source  Source
	store   Store
	now     func() time.Time
	trigger chan struct{}
	status  Status
	scopes  ScopeResolver
	history time.Duration
	chunk   time.Duration
	mu      sync.Mutex
}

// Option configures a Collector.
type Option func(*Collector)

// WithHistory sets how far back the first sync reaches.
func WithHistory(history time.Duration) Option {
	return func(c *Collector) { c.history = history }
}

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option {
	return func(c *Collector) { c.now = now }
}

// NewCollector returns a collector syncing the pull requests matching every
// scope that scopes lists at the start of each sync.
func NewCollector(source Source, store Store, scopes ScopeResolver, opts ...Option) *Collector {
	collector := &Collector{
		source:  source,
		store:   store,
		scopes:  scopes,
		history: defaultHistory,
		chunk:   defaultChunk,
		now:     time.Now,
		trigger: make(chan struct{}, 1),
	}
	for _, opt := range opts {
		opt(collector)
	}

	return collector
}

// Sync resolves the scopes, then fetches the pull requests of each one
// updated since its previous sync, a week at a time, and returns how many it
// stored. A scope never synced before reads the whole history. Open pull
// requests stored without ReviewedCode are then re-read one by one, since no
// search returns them until they change.
func (c *Collector) Sync(ctx context.Context) (int, error) {
	scopes, err := c.scopes(ctx)
	if err != nil {
		return 0, fmt.Errorf("couldn't list scopes: %w", err)
	}

	synced := 0

	for _, scope := range scopes {
		if err := ctx.Err(); err != nil {
			return synced, err
		}

		count, err := c.syncScope(ctx, scope)
		synced += count

		if err != nil {
			return synced, fmt.Errorf("couldn't sync scope %q: %w", scope, err)
		}
	}

	refreshed, err := c.refreshMissingReviewedCode(ctx)

	return synced + refreshed, err
}

// Refresh re-reads one pull request, after a webhook said it changed.
func (c *Collector) Refresh(ctx context.Context, repo string, number int) error {
	pr, err := c.source.GetPullRequest(ctx, repo, number)
	if err != nil {
		return fmt.Errorf("couldn't fetch %s#%d: %w", repo, number, err)
	}

	if err := c.store.UpsertPullRequests(ctx, []*model.PullRequest{pr}); err != nil {
		return fmt.Errorf("couldn't store %s#%d: %w", repo, number, err)
	}

	return nil
}

// Trigger asks Run for a sync now. A sync already asked for absorbs it.
func (c *Collector) Trigger() {
	select {
	case c.trigger <- struct{}{}:
	default:
	}
}

// Status returns the outcome of the latest sync.
func (c *Collector) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.status
}

// Run syncs right away, then every interval and on Trigger, until ctx ends.
// A sync paused by GitHub's rate limit resumes when the pause ends.
func (c *Collector) Run(ctx context.Context, interval time.Duration) {
	for {
		c.runOnce(ctx)

		timer := time.NewTimer(c.nextWait(interval))

		select {
		case <-ctx.Done():
			timer.Stop()

			return
		case <-timer.C:
		case <-c.trigger:
			timer.Stop()
		}
	}
}

func (c *Collector) nextWait(interval time.Duration) time.Duration {
	pausedUntil := c.Status().PausedUntil
	if pausedUntil.IsZero() {
		return interval
	}

	return max(pausedUntil.Sub(c.now()), minPauseWait)
}

func (c *Collector) runOnce(ctx context.Context) {
	c.markRunning()
	started := c.now()

	synced, err := c.Sync(ctx)
	status := Status{FinishedAt: c.now(), Synced: synced}

	var paused retryLater

	switch {
	case errors.As(err, &paused):
		status.PausedUntil = paused.RetryAt()
		slog.WarnContext(ctx, "paused sync for GitHub's rate limit", "error", err, "count", synced,
			"until", status.PausedUntil)
	case err != nil:
		status.Err = err
		slog.ErrorContext(ctx, "couldn't sync pull requests", "error", err)
	default:
		slog.InfoContext(ctx, "synced pull requests", "count", synced,
			"duration", c.now().Sub(started).Round(time.Millisecond))
	}

	c.setStatus(status)
}

func (c *Collector) markRunning() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.status.IsRunning = true
}

func (c *Collector) setStatus(status Status) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.status = status
}

func (c *Collector) syncScope(ctx context.Context, scope string) (int, error) {
	syncedUntil, err := c.store.GetSyncedUntil(ctx, scope)
	if err != nil {
		return 0, fmt.Errorf("couldn't read sync state: %w", err)
	}

	now := c.now().UTC()

	from := now.Add(-c.history)
	if syncedUntil.After(from) {
		from = syncedUntil.Add(-overlap)
	}

	synced := 0

	for from.Before(now) {
		to := from.Add(c.chunk)
		if to.After(now) {
			to = now
		}

		prs, err := c.source.ListPullRequests(ctx, scope, from, to)
		if err != nil {
			return synced, fmt.Errorf("couldn't list pull requests updated %s..%s: %w",
				from.Format(time.DateOnly), to.Format(time.DateOnly), err)
		}

		if err := c.store.UpsertPullRequests(ctx, prs); err != nil {
			return synced, fmt.Errorf("couldn't store pull requests: %w", err)
		}

		if err := c.store.UpsertSyncedUntil(ctx, scope, to); err != nil {
			return synced, fmt.Errorf("couldn't record sync state: %w", err)
		}

		synced += len(prs)
		from = to
	}

	return synced, nil
}

// refreshMissingReviewedCode skips the pull requests GitHub no longer
// returns, such as those of a deleted repository, so that they never fail
// the whole sync.
func (c *Collector) refreshMissingReviewedCode(ctx context.Context) (int, error) {
	refs, err := c.store.ListOpenPullRequestsMissingReviewedCode(ctx)
	if err != nil {
		return 0, fmt.Errorf("couldn't list pull requests missing reviewed code: %w", err)
	}

	refreshed := 0

	for _, ref := range refs {
		err := c.Refresh(ctx, ref.Repo, ref.Number)

		var paused retryLater

		switch {
		case err == nil:
			refreshed++
		case ctx.Err() != nil || errors.As(err, &paused):
			return refreshed, err
		default:
			slog.WarnContext(ctx, "couldn't refresh pull request missing reviewed code", "error", err,
				"repo", ref.Repo, "number", ref.Number)
		}
	}

	return refreshed, nil
}
