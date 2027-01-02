// Package health tells monitoring tools whether teampulse can use its
// database, and when it last synced with GitHub.
package health

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

const (
	databaseTimeout = 2 * time.Second

	metricsContentType = "text/plain; version=0.0.4; charset=utf-8"
	lastSuccessMetric  = "teampulse_last_successful_sync_timestamp_seconds"
	lastSuccessHeader  = "# HELP " + lastSuccessMetric +
		" When the last sync that completed for every scope finished, absent before the first one.\n" +
		"# TYPE " + lastSuccessMetric + " gauge\n"
)

// Store reads the database file.
type Store interface {
	// GetLastSuccessfulSync returns the zero time when no sync succeeded yet,
	// and fails when the database cannot be used.
	GetLastSuccessfulSync(ctx context.Context) (time.Time, error)
}

// Server answers health checks and metric scrapes. Anyone can read its
// replies, so they never hold a name or the detail of an error.
type Server struct {
	store Store
}

// NewServer returns a server checking store.
func NewServer(store Store) *Server {
	return &Server{store: store}
}

// Routes registers the health and metrics URLs on mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.loadLastSuccess(w, r); ok {
		write(w, r, "ok\n")
	}
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	lastSuccess, ok := s.loadLastSuccess(w, r)
	if !ok {
		return
	}

	metrics := lastSuccessHeader
	if !lastSuccess.IsZero() {
		metrics += lastSuccessMetric + " " + strconv.FormatInt(lastSuccess.Unix(), 10) + "\n"
	}

	w.Header().Set("Content-Type", metricsContentType)
	write(w, r, metrics)
}

func (s *Server) loadLastSuccess(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()

	lastSuccess, err := s.store.GetLastSuccessfulSync(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "couldn't read the database", "error", err, "path", r.URL.Path)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)

		return time.Time{}, false
	}

	return lastSuccess, true
}

func write(w http.ResponseWriter, r *http.Request, body string) {
	if _, err := io.WriteString(w, body); err != nil {
		slog.WarnContext(r.Context(), "couldn't answer", "error", err, "path", r.URL.Path)
	}
}
