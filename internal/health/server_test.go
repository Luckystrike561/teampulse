package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
)

type storeFunc func(ctx context.Context) (time.Time, error)

func (f storeFunc) GetLastSuccessfulSync(ctx context.Context) (time.Time, error) { return f(ctx) }

func get(t *testing.T, store Store, path string) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	NewServer(store).Routes(mux)

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))

	return recorder
}

func TestServer(t *testing.T) {
	t.Parallel()

	const (
		header = "# HELP teampulse_last_successful_sync_timestamp_seconds When the last sync that completed for " +
			"every scope finished, absent before the first one.\n" +
			"# TYPE teampulse_last_successful_sync_timestamp_seconds gauge\n"
		plainText   = "text/plain; charset=utf-8"
		unavailable = "database unavailable\n"
	)

	cases := []struct {
		name            string
		path            string
		lastSuccess     time.Time
		err             error
		wantStatus      int
		wantContentType string
		wantBody        string
	}{
		{
			name: "Success healthy before the first sync", path: "/healthz",
			wantStatus: http.StatusOK, wantContentType: plainText, wantBody: "ok\n",
		},
		{
			name: "Error health of an unusable database", path: "/healthz", err: errors.New("no file /data/acme.db"),
			wantStatus: http.StatusServiceUnavailable, wantContentType: plainText, wantBody: unavailable,
		},
		{
			name: "Success metric", path: "/metrics", lastSuccess: time.Unix(1791212400, 0),
			wantStatus: http.StatusOK, wantContentType: "text/plain; version=0.0.4; charset=utf-8",
			wantBody: header + "teampulse_last_successful_sync_timestamp_seconds 1791212400\n",
		},
		{
			name: "Success no value before the first sync", path: "/metrics",
			wantStatus: http.StatusOK, wantContentType: "text/plain; version=0.0.4; charset=utf-8", wantBody: header,
		},
		{
			name: "Error metric of an unusable database", path: "/metrics", err: errors.New("no file /data/acme.db"),
			wantStatus: http.StatusServiceUnavailable, wantContentType: plainText, wantBody: unavailable,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			reply := get(t, storeFunc(func(context.Context) (time.Time, error) { return c.lastSuccess, c.err }), c.path)

			assert.Equal(t, c.wantStatus, reply.Code)
			assert.Equal(t, c.wantContentType, reply.Header().Get("Content-Type"))
			assert.Equal(t, c.wantBody, reply.Body.String())
		})
	}
}

func TestServer_databaseThatHangs(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/healthz", "/metrics"} {
		t.Run("Error "+path, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				asked := time.Now()

				reply := get(t, storeFunc(func(ctx context.Context) (time.Time, error) {
					<-ctx.Done()

					return time.Time{}, ctx.Err()
				}), path)

				assert.Equal(t, http.StatusServiceUnavailable, reply.Code)
				assert.Equal(t, 2*time.Second, time.Since(asked))
			})
		})
	}
}
