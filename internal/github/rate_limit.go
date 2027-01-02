package github

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"
)

const (
	// secondaryLimitWait is how long GitHub asks a client to wait after a
	// secondary rate limit that names no retry time.
	secondaryLimitWait = time.Minute
	percent            = 100
)

// RateLimit is the GraphQL point budget GitHub reported for the token.
type RateLimit struct {
	ResetAt   time.Time
	Limit     int
	Remaining int
}

// RateLimitError says a query was refused until ResetAt: by GitHub, or by
// the client itself to keep the reserve left to other uses of the token.
type RateLimitError struct {
	ResetAt time.Time
	// IsReserve reports the client held the query back without sending it.
	IsReserve bool
}

func (e *RateLimitError) Error() string {
	if e.IsReserve {
		return "holding back until " + e.ResetAt.Format(time.RFC3339) +
			" to leave the rest of the GitHub rate limit to other uses of the token"
	}

	return "rate limited by GitHub until " + e.ResetAt.Format(time.RFC3339)
}

// Unwrap makes every RateLimitError match ErrRateLimited.
func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// RetryAt is when GitHub can be queried again.
func (e *RateLimitError) RetryAt() time.Time {
	return e.ResetAt
}

// WithRateLimitReserve keeps reservePercent of the token's GraphQL points
// for other uses of the token: once fewer remain, queries wait for the reset.
func WithRateLimitReserve(reservePercent int) Option {
	return func(c *Client) { c.reservePercent = reservePercent }
}

// RateLimit returns the budget GitHub reported with its latest reply, zero
// before the first one.
func (c *Client) RateLimit() RateLimit {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.rateLimit
}

// holdBack refuses a query while GitHub asked to wait, or while the budget
// left is below the reserve.
func (c *Client) holdBack() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if now.Before(c.blockedUntil) {
		return &RateLimitError{ResetAt: c.blockedUntil}
	}

	budget := c.rateLimit
	if budget.Limit == 0 || !now.Before(budget.ResetAt) {
		return nil
	}

	if budget.Remaining*percent < budget.Limit*c.reservePercent {
		return &RateLimitError{ResetAt: budget.ResetAt, IsReserve: true}
	}

	return nil
}

func (c *Client) recordRateLimit(header http.Header) {
	budget, ok := rateLimitOf(header)
	if !ok {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.rateLimit = budget
}

// blockUntilRetry follows GitHub's advice for a refused query: Retry-After
// when sent, the reset when the budget is spent, otherwise a minute.
func (c *Client) blockUntilRetry(header http.Header) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	until := now.Add(secondaryLimitWait)

	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if c.rateLimit.Limit > 0 && c.rateLimit.Remaining == 0 && c.rateLimit.ResetAt.After(now) {
		until = c.rateLimit.ResetAt
	}

	c.blockedUntil = until

	return &RateLimitError{ResetAt: until}
}

// isRateLimit tells a rate limit from a missing permission, since GitHub
// answers 403 to both. The usual rate limit headers, with points left, come
// with a missing permission too. A secondary limit may have only its message.
func isRateLimit(resp *http.Response, body []byte) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		return resp.Header.Get("Retry-After") != "" ||
			resp.Header.Get("X-Ratelimit-Remaining") == "0" ||
			bytes.Contains(bytes.ToLower(body), []byte("secondary rate limit"))
	default:
		return false
	}
}

func rateLimitOf(header http.Header) (RateLimit, bool) {
	limit, errLimit := strconv.Atoi(header.Get("X-Ratelimit-Limit"))
	remaining, errRemaining := strconv.Atoi(header.Get("X-Ratelimit-Remaining"))
	reset, errReset := strconv.ParseInt(header.Get("X-Ratelimit-Reset"), 10, 64)

	if errors.Join(errLimit, errRemaining, errReset) != nil {
		return RateLimit{}, false
	}

	return RateLimit{Limit: limit, Remaining: remaining, ResetAt: time.Unix(reset, 0)}, true
}
