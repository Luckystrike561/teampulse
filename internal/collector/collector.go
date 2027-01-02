// Package collector keeps the store in step with GitHub: a periodic
// incremental sync plus single pull request refreshes driven by webhooks.
package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

//go:generate go tool mockgen -source=collector.go -destination=collector_mock.go -package=collector -write_package_comment=false

// Source fetches pull requests from GitHub.
type Source interface {
	// ListPullRequests sets HasUnreadEvents on the pull requests only
	// GetPullRequest reads whole.
	ListPullRequests(ctx context.Context, scope string, from, to time.Time) ([]*model.PullRequest, error)
	// ListOpenPullRequestChecks returns the CI state of the pull requests of
	// ids that are still open, by ID.
	ListOpenPullRequestChecks(ctx context.Context, ids []string) (map[string]model.CheckState, error)
	GetPullRequest(ctx context.Context, repo string, number int) (*model.PullRequest, error)
}

// ProgressStore persists how far the sync got.
type ProgressStore interface {
	GetSyncedUntil(ctx context.Context, scope string) (time.Time, error)
	// UpsertSyncedRange records how far scope is synced, and since when
	// without a gap.
	UpsertSyncedRange(ctx context.Context, scope string, read model.SyncedRange) error
	// UpdateListedScopes records which scopes the stored history must cover.
	UpdateListedScopes(ctx context.Context, scopes []string) error
	// UpsertLastSuccessfulSync records when a sync completed for every scope.
	UpsertLastSuccessfulSync(ctx context.Context, finishedAt time.Time) error
}

// Store persists pull requests and how far the sync got.
type Store interface {
	ProgressStore

	ListOpenPullRequestsMissingReviewedCode(ctx context.Context) ([]model.PullRequestRef, error)
	// ListUnreadPullRequests lists the pull requests whose latest timeline
	// is still to be read whole, in the order to read them.
	ListUnreadPullRequests(ctx context.Context) ([]model.PullRequestRef, error)
	// UpsertUnreadPullRequest lists ref as unread, after all the others.
	UpsertUnreadPullRequest(ctx context.Context, ref model.PullRequestRef) error
	DeleteUnreadPullRequest(ctx context.Context, ref model.PullRequestRef) error
	// ListOpenPullRequestIDs lists IDs in the same order at every call.
	ListOpenPullRequestIDs(ctx context.Context) ([]string, error)
	UpdateOpenPullRequestChecks(ctx context.Context, checks map[string]model.CheckState) error
	// UpsertPullRequests lists those with HasUnreadEvents as unread instead
	// of storing them, and stops listing the others.
	UpsertPullRequests(ctx context.Context, prs []*model.PullRequest) error
}

const (
	defaultHistory = 90 * 24 * time.Hour
	// chunk keeps every search under GitHub's cap of 1,000 results per query.
	defaultChunk = 7 * 24 * time.Hour
	// overlap re-reads the end of the previous sync, because GitHub's search
	// index lags behind updates by up to a few minutes.
	overlap = 15 * time.Minute
	// checksBatchSize is the most pull requests GitHub reads by ID at once.
	checksBatchSize = 100
	// minPauseWait keeps Run from spinning when a pause ends as it is read.
	minPauseWait = time.Second
	// unreadTimeout bounds recording a failed read, which must still happen
	// when the read failed because its context ended.
	unreadTimeout = 10 * time.Second
)

// retryLater is an error from a Source that asks to wait before querying
// GitHub again, such as a rate limit.
type retryLater interface {
	RetryAt() time.Time
}

// tokenRefusal is an error from a Source that can be about the token instead
// of what was asked with it, so that every other query would fail as well.
type tokenRefusal interface {
	IsTokenRefused() bool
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

	// readInSync holds the IDs of the pull requests stored in full since the
	// current sync started. storeMu guards it, and is held while storing, so
	// that a check status read earlier never replaces what a webhook stored.
	readInSync map[string]struct{}
	// latestRead numbers the reads in the order they started, and storedRead
	// holds the one each pull request was last stored from, by ID. A read
	// that took longer than a newer one never replaces what that one stored.
	// storeMu guards both.
	latestRead int
	storedRead map[string]int
	storeMu    sync.Mutex
	// lastCheckedID is where the previous refresh of the checks stopped. Only
	// Sync uses it, and Sync never runs twice at once.
	lastCheckedID string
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

		readInSync: map[string]struct{}{},
		storedRead: map[string]int{},
	}
	for _, opt := range opts {
		opt(collector)
	}

	return collector
}

// Sync resolves the scopes, then fetches the pull requests of each one
// updated since its previous sync, a week at a time, and returns how many it
// stored. A scope never synced before reads the whole history. The pull
// requests whose timeline is not stored whole, and the open ones stored
// without ReviewedCode, are then read one by one. Last, the CI state of every
// open pull request this sync has not read is refreshed, since a finishing
// check does not change the date the search uses. Only a sync that did all of
// this is recorded as successful. Calls must not overlap.
func (c *Collector) Sync(ctx context.Context) (int, error) {
	c.forgetReadInSync()

	scopes, err := c.scopes(ctx)
	if err != nil {
		return 0, fmt.Errorf("couldn't list scopes: %w", err)
	}

	if err := c.store.UpdateListedScopes(ctx, scopes); err != nil {
		return 0, fmt.Errorf("couldn't record scopes: %w", err)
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

	refreshed, err := c.refreshIncomplete(ctx)
	synced += refreshed

	if err != nil {
		return synced, err
	}

	if err := c.refreshChecks(ctx); err != nil {
		return synced, err
	}

	if err := c.store.UpsertLastSuccessfulSync(ctx, c.now()); err != nil {
		return synced, fmt.Errorf("couldn't record the successful sync: %w", err)
	}

	return synced, nil
}

// Refresh re-reads one pull request, after a webhook said it changed. When
// reading it fails, the next sync reads it again.
func (c *Collector) Refresh(ctx context.Context, repo string, number int) error {
	read := c.startRead()

	pr, err := c.source.GetPullRequest(ctx, repo, number)
	if err != nil {
		return errors.Join(fmt.Errorf("couldn't fetch %s#%d: %w", repo, number, err),
			c.markUnread(ctx, model.PullRequestRef{Repo: repo, Number: number}))
	}

	if _, err := c.storePullRequests(ctx, read, []*model.PullRequest{pr}); err != nil {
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

		read := c.startRead()

		prs, err := c.source.ListPullRequests(ctx, scope, from, to)
		if err != nil {
			return synced, fmt.Errorf("couldn't list pull requests updated %s..%s: %w",
				from.Format(time.DateOnly), to.Format(time.DateOnly), err)
		}

		stored, err := c.storePullRequests(ctx, read, prs)
		if err != nil {
			return synced, fmt.Errorf("couldn't store pull requests: %w", err)
		}

		syncedRange := model.SyncedRange{From: from, To: to, IsCaughtUp: to.Equal(now)}
		if err := c.store.UpsertSyncedRange(ctx, scope, syncedRange); err != nil {
			return synced, fmt.Errorf("couldn't record sync state: %w", err)
		}

		synced += stored
		from = to
	}

	return synced, nil
}

// refreshIncomplete skips the pull requests it cannot read, such as those of
// a deleted repository, so that they never fail the whole sync. Each one it
// could not read goes after the others, so that the next sync never spends
// its points on the same ones first. A refused token is not about one pull
// request, so it does fail the sync.
func (c *Collector) refreshIncomplete(ctx context.Context) (int, error) {
	refs, err := c.listIncomplete(ctx)
	if err != nil {
		return 0, err
	}

	refreshed := 0

	for _, ref := range refs {
		err := c.Refresh(ctx, ref.Repo, ref.Number)
		if err == nil {
			// Storing it did not stop listing ref if its repository was renamed.
			err = c.store.DeleteUnreadPullRequest(ctx, ref)
		}

		switch {
		case err == nil:
			refreshed++
		case ctx.Err() != nil || isAboutEveryQuery(err):
			return refreshed, err
		default:
			slog.WarnContext(ctx, "couldn't refresh incomplete pull request", "error", err,
				"repo", ref.Repo, "number", ref.Number)
		}
	}

	return refreshed, nil
}

func isAboutEveryQuery(err error) bool {
	var (
		paused  retryLater
		refusal tokenRefusal
	)

	return errors.As(err, &paused) || (errors.As(err, &refusal) && refusal.IsTokenRefused())
}

func (c *Collector) listIncomplete(ctx context.Context) ([]model.PullRequestRef, error) {
	missing, err := c.store.ListOpenPullRequestsMissingReviewedCode(ctx)
	if err != nil {
		return nil, fmt.Errorf("couldn't list pull requests missing reviewed code: %w", err)
	}

	refs, err := c.store.ListUnreadPullRequests(ctx)
	if err != nil {
		return nil, fmt.Errorf("couldn't list unread pull requests: %w", err)
	}

	unread := make(map[model.PullRequestRef]struct{}, len(refs))
	for _, ref := range refs {
		unread[ref] = struct{}{}
	}

	for _, ref := range missing {
		if _, ok := unread[ref]; !ok {
			refs = append(refs, ref)
		}
	}

	return refs, nil
}

func (c *Collector) markUnread(ctx context.Context, ref model.PullRequestRef) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unreadTimeout)
	defer cancel()

	if err := c.store.UpsertUnreadPullRequest(ctx, ref); err != nil {
		return fmt.Errorf("couldn't list %s#%d as unread: %w", ref.Repo, ref.Number, err)
	}

	return nil
}

// refreshChecks starts after the last pull request the previous refresh
// reached, so that pauses and failures never keep the same ones from being
// read.
func (c *Collector) refreshChecks(ctx context.Context) error {
	ids, err := c.store.ListOpenPullRequestIDs(ctx)
	if err != nil {
		return fmt.Errorf("couldn't list open pull requests: %w", err)
	}

	for batch := range slices.Chunk(c.listUnreadFromLastChecked(ids), checksBatchSize) {
		err := c.refreshChecksOf(ctx, batch)

		var paused retryLater
		if ctx.Err() != nil || errors.As(err, &paused) {
			return err
		}

		c.lastCheckedID = batch[len(batch)-1]

		if err != nil {
			return err
		}
	}

	return nil
}

func (c *Collector) refreshChecksOf(ctx context.Context, ids []string) error {
	checks, err := c.source.ListOpenPullRequestChecks(ctx, ids)
	if err != nil {
		return fmt.Errorf("couldn't read the checks of %d pull requests: %w", len(ids), err)
	}

	c.storeMu.Lock()
	defer c.storeMu.Unlock()

	maps.DeleteFunc(checks, func(id string, _ model.CheckState) bool { return c.isReadInSync(id) })

	if err := c.store.UpdateOpenPullRequestChecks(ctx, checks); err != nil {
		return fmt.Errorf("couldn't store the checks of %d pull requests: %w", len(checks), err)
	}

	return nil
}

// listUnreadFromLastChecked lists the sorted ids this sync has not read,
// those after lastCheckedID first.
func (c *Collector) listUnreadFromLastChecked(ids []string) []string {
	c.storeMu.Lock()
	defer c.storeMu.Unlock()

	unread := slices.DeleteFunc(ids, c.isReadInSync)

	start, isFound := slices.BinarySearch(unread, c.lastCheckedID)
	if isFound {
		start++
	}

	return slices.Concat(unread[start:], unread[:start])
}

// startRead must be called before querying GitHub for pull requests to store.
func (c *Collector) startRead() int {
	c.storeMu.Lock()
	defer c.storeMu.Unlock()

	c.latestRead++

	return c.latestRead
}

// storePullRequests stores prs, which read returned, except those already
// stored from a newer read. It returns how many it stored whole.
func (c *Collector) storePullRequests(ctx context.Context, read int, prs []*model.PullRequest) (int, error) {
	c.storeMu.Lock()
	defer c.storeMu.Unlock()

	current := make([]*model.PullRequest, 0, len(prs))
	for _, pr := range prs {
		if c.storedRead[pr.ID] <= read {
			current = append(current, pr)
		}
	}

	if err := c.store.UpsertPullRequests(ctx, current); err != nil {
		return 0, err
	}

	stored := 0

	for _, pr := range current {
		if pr.HasUnreadEvents {
			continue
		}

		c.readInSync[pr.ID] = struct{}{}
		c.storedRead[pr.ID] = read
		stored++
	}

	return stored, nil
}

func (c *Collector) forgetReadInSync() {
	c.storeMu.Lock()
	defer c.storeMu.Unlock()

	clear(c.readInSync)
}

// isReadInSync must be called with storeMu held.
func (c *Collector) isReadInSync(id string) bool {
	_, ok := c.readInSync[id]

	return ok
}
