// Package github reads pull requests and their timelines from the GitHub
// GraphQL API.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

// DefaultEndpoint is github.com's GraphQL API.
const DefaultEndpoint = "https://api.github.com/graphql"

// searchPageSize stays at 25 because each pull request brings up to 100
// timeline items, and GitHub rejects queries whose node estimate tops 500,000.
const searchPageSize = 25

// countPullRequestsQuery costs one point, against about one per pull
// request asked for by a search page, since GitHub prices a query by its
// page sizes before running it. Counting first keeps an empty search cheap.
const countPullRequestsQuery = `
query CountPullRequests($query: String!) {
  search(query: $query, type: ISSUE, first: 1) { issueCount }
}`

// maxErrorBodyBytes bounds how much of a failed reply ends up in an error.
const maxErrorBodyBytes = 2048

// ErrRateLimited is returned when GitHub refuses a query for exceeding the
// rate limit.
var ErrRateLimited = errors.New("rate limited by GitHub")

// Client reads pull requests through the GraphQL API with one token.
type Client struct {
	httpClient *http.Client
	endpoint   string
	token      string
	// rateLimit and blockedUntil are guarded by mu, since a sync and a
	// webhook refresh can query at the same time.
	rateLimit      RateLimit
	blockedUntil   time.Time
	reservePercent int
	mu             sync.Mutex
}

// Option configures a Client.
type Option func(*Client)

// WithEndpoint points the client at another GraphQL endpoint, such as a
// GitHub Enterprise server or a test server.
func WithEndpoint(endpoint string) Option {
	return func(c *Client) { c.endpoint = endpoint }
}

// WithHTTPClient replaces the default HTTP client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) { c.httpClient = httpClient }
}

// NewClient returns a client authenticated with token.
func NewClient(token string, opts ...Option) *Client {
	client := &Client{
		httpClient: &http.Client{Timeout: time.Minute},
		endpoint:   DefaultEndpoint,
		token:      token,
	}
	for _, opt := range opts {
		opt(client)
	}

	return client
}

// ListPullRequests lists the pull requests matching scope (search
// qualifiers such as "org:acme" or "repo:acme/api") updated between from
// and to. Those with more than 100 timeline items have HasUnreadEvents set:
// GetPullRequest reads them whole.
func (c *Client) ListPullRequests(ctx context.Context, scope string, from, to time.Time) ([]*model.PullRequest, error) {
	query := fmt.Sprintf("is:pr %s updated:%s..%s",
		scope, from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339))

	var (
		prs    []*model.PullRequest
		cursor *string
	)

	count, err := c.countPullRequests(ctx, query)
	if err != nil || count == 0 {
		return nil, err
	}

	pageSize := min(count, searchPageSize)

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var reply searchReply

		vars := map[string]any{"query": query, "first": pageSize, "after": cursor}
		if err := c.do(ctx, searchPullRequestsQuery, vars, &reply); err != nil {
			return nil, err
		}

		for _, node := range reply.Search.Nodes {
			prs = append(prs, node.toModel())
		}

		if !reply.Search.PageInfo.HasNextPage {
			return prs, nil
		}

		cursor = &reply.Search.PageInfo.EndCursor
	}
}

// GetPullRequest reads one pull request with its whole timeline.
func (c *Client) GetPullRequest(ctx context.Context, repo string, number int) (*model.PullRequest, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("couldn't parse repository %q: want owner/name", repo)
	}

	var reply repositoryReply

	vars := map[string]any{"owner": owner, "name": name, "number": number}
	if err := c.do(ctx, getPullRequestQuery, vars, &reply); err != nil {
		return nil, err
	}

	if reply.Repository.PullRequest == nil {
		return nil, fmt.Errorf("couldn't find pull request %s#%d", repo, number)
	}

	if err := c.readRestOfTimeline(ctx, reply.Repository.PullRequest); err != nil {
		return nil, fmt.Errorf("couldn't read the whole timeline of %s#%d: %w", repo, number, err)
	}

	return reply.Repository.PullRequest.toModel(), nil
}

// ListOpenPullRequestChecks reads the CI state of up to 100 pull requests by
// ID. It leaves out the ones no longer open, and the ones GitHub does not
// return, such as those of a deleted repository.
func (c *Client) ListOpenPullRequestChecks(ctx context.Context, ids []string) (map[string]model.CheckState, error) {
	var reply checksReply

	err := c.do(ctx, listPullRequestChecksQuery, map[string]any{"ids": ids}, &reply)
	if partial, ok := errors.AsType[*partialReplyError](err); ok {
		err = partial.decodeNodes(ctx, ids, &reply)
	}

	if err != nil {
		return nil, err
	}

	checks := make(map[string]model.CheckState, len(reply.Nodes))

	for _, node := range reply.Nodes {
		if node != nil && stateOf(node.State) == model.PullRequestStateOpen {
			checks[node.ID] = node.Commits.checks()
		}
	}

	return checks, nil
}

func (c *Client) readRestOfTimeline(ctx context.Context, pr *pullRequestNode) error {
	timeline := &pr.TimelineItems
	for timeline.PageInfo.HasNextPage {
		var reply timelineReply

		vars := map[string]any{"id": pr.ID, "cursor": timeline.PageInfo.EndCursor}
		if err := c.do(ctx, listTimelineItemsQuery, vars, &reply); err != nil {
			return err
		}

		if reply.Node == nil {
			return errors.New("GitHub no longer returns the pull request")
		}

		timeline.appendPage(reply.Node.TimelineItems)
	}

	return nil
}

func (c *Client) countPullRequests(ctx context.Context, query string) (int, error) {
	var reply struct {
		Search struct {
			IssueCount int `json:"issueCount"`
		} `json:"search"`
	}

	if err := c.do(ctx, countPullRequestsQuery, map[string]any{"query": query}, &reply); err != nil {
		return 0, err
	}

	return reply.Search.IssueCount, nil
}

type graphqlRequest struct {
	Variables map[string]any `json:"variables"`
	Query     string         `json:"query"`
}

type graphqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	// Path leads to the field the error is about, with names and indexes.
	Path []any `json:"path"`
}

// nodeIndex is the position of the node the error is about in a nodes(ids:)
// query, false when it is about the whole query.
func (e *graphqlError) nodeIndex() (int, bool) {
	if len(e.Path) < 2 || e.Path[0] != "nodes" {
		return 0, false
	}

	index, ok := e.Path[1].(float64)

	return int(index), ok
}

// partialReplyError is a reply with errors, and the data GitHub could still
// read.
type partialReplyError struct {
	data   json.RawMessage
	errors []graphqlError
}

func (e *partialReplyError) Error() string {
	return "couldn't query GitHub: " + e.errors[0].Message
}

// decodeNodes decodes the nodes GitHub could read, and logs and clears the
// others. It returns e when an error is not about a single node.
func (e *partialReplyError) decodeNodes(ctx context.Context, ids []string, into *checksReply) error {
	if err := json.Unmarshal(e.data, into); err != nil {
		return e
	}

	for _, nodeError := range e.errors {
		index, ok := nodeError.nodeIndex()
		if !ok || index >= len(into.Nodes) || index >= len(ids) {
			return e
		}

		into.Nodes[index] = nil

		slog.WarnContext(ctx, "couldn't read the checks of a pull request", "error", nodeError.Message,
			"pull_request_id", ids[index])
	}

	return nil
}

// statusError is a reply whose status says the query was not answered, for
// another reason than a rate limit.
type statusError struct {
	status string
	detail []byte
	code   int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("couldn't query GitHub: %s: %s", e.status, e.detail)
}

// IsTokenRefused reports whether GitHub doesn't accept the token, or not
// with the permissions it has. What the query asked for is not the cause:
// GitHub answers 200 with an error in the body when it is.
func (e *statusError) IsTokenRefused() bool {
	return e.code == http.StatusUnauthorized || e.code == http.StatusForbidden
}

type graphqlReply struct {
	Data   json.RawMessage `json:"data"`
	Errors []graphqlError  `json:"errors"`
}

func (c *Client) do(ctx context.Context, query string, vars map[string]any, into any) error {
	if err := c.holdBack(); err != nil {
		return err
	}

	body, err := json.Marshal(graphqlRequest{Query: query, Variables: vars})
	if err != nil {
		return fmt.Errorf("couldn't encode query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("couldn't build request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach GitHub: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // a close error after the body was read changes nothing

	c.recordRateLimit(resp.Header)

	err = decodeReply(resp, into)
	if errors.Is(err, ErrRateLimited) {
		return c.blockUntilRetry(resp.Header)
	}

	return err
}

func decodeReply(resp *http.Response, into any) error {
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		if isRateLimit(resp, detail) {
			return ErrRateLimited
		}

		return &statusError{status: resp.Status, code: resp.StatusCode, detail: bytes.TrimSpace(detail)}
	}

	var reply graphqlReply
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return fmt.Errorf("couldn't decode GitHub reply: %w", err)
	}

	if len(reply.Errors) > 0 {
		if reply.Errors[0].Type == "RATE_LIMIT" || reply.Errors[0].Type == "RATE_LIMITED" {
			return ErrRateLimited
		}

		return &partialReplyError{data: reply.Data, errors: reply.Errors}
	}

	if err := json.Unmarshal(reply.Data, into); err != nil {
		return fmt.Errorf("couldn't decode GitHub data: %w", err)
	}

	return nil
}
