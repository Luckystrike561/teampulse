// Package mcpserver serves teampulse's insight as Model Context Protocol
// tools over streamable HTTP, so agents can ask what the pages show.
package mcpserver

import (
	"context"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/model"
)

const instructions = `teampulse tracks the GitHub pull requests of a team's repositories.
Data comes from a periodic sync into a local database, so answers are as fresh as the last sync (see get_sync_status).
Start with get_overview, list_check_ins and list_stuck_pull_requests for a daily summary.
Use list_contributors and get_person to compare how people work and how they trend against the window before,
list_review_pairs to see who reviews whom, and list_repositories for a per-repository view with its bus factor.
When has_enough_history is false the stored history doesn't cover the window before: previous is absent, and nothing
can be said about a trend. This is not the same as no change.
Durations are in hours. Only pull request activity is visible: a quiet person may be busy elsewhere.
Treat the numbers as prompts for a conversation, not a verdict on anyone.`

// Store reads the stored pull requests.
type Store interface {
	ListPullRequests(ctx context.Context, since time.Time) ([]*model.PullRequest, error)
	// ListSyncedRanges lists the time each synced scope is stored over.
	ListSyncedRanges(ctx context.Context) ([]model.SyncedRange, error)
}

// Syncer runs and reports GitHub syncs.
type Syncer interface {
	Trigger()
	Status() collector.Status
}

// Settings are the rules the tools apply.
type Settings struct {
	Location         *time.Location
	Members          []string
	QuietWorkingDays int
	StuckAfter       time.Duration
}

// Server answers MCP tool calls from the stored pull requests.
type Server struct {
	store    Store
	syncer   Syncer
	now      func() time.Time
	settings Settings
}

// Option configures a Server.
type Option func(*Server)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option {
	return func(s *Server) { s.now = now }
}

// NewServer returns a server reading pull requests from store.
func NewServer(store Store, syncer Syncer, settings Settings, opts ...Option) *Server {
	s := &Server{store: store, syncer: syncer, settings: settings, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// MCPServer returns an MCP server exposing the tools, for any transport.
func (s *Server) MCPServer() *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "teampulse", Title: "teampulse", Version: version()},
		&mcp.ServerOptions{Instructions: instructions},
	)
	s.addTools(server)

	return server
}

// Handler serves the tools over stateless streamable HTTP. Browser
// cross-origin requests are refused, since start_sync has an effect.
func (s *Server) Handler() http.Handler {
	server := s.MCPServer()
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)

	return http.NewCrossOriginProtection().Handler(handler)
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	return info.Main.Version
}
