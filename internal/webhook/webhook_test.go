package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type refreshRecorder struct {
	refreshed chan pullRequestRef
}

func (r *refreshRecorder) Refresh(_ context.Context, repo string, number int) error {
	r.refreshed <- pullRequestRef{Repo: repo, Number: number}

	return nil
}

func sign(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestHandler_ServeHTTP(t *testing.T) {
	t.Parallel()

	const payload = `{"repository":{"full_name":"acme/api"},"pull_request":{"number":7}}`

	cases := []struct {
		name        string
		signature   string
		wantStatus  int
		wantRefresh []pullRequestRef
	}{
		{
			name:        "Success signed delivery refreshes its pull request",
			signature:   sign("secret", payload),
			wantStatus:  http.StatusAccepted,
			wantRefresh: []pullRequestRef{{Repo: "acme/api", Number: 7}},
		},
		{name: "Error wrong secret", signature: sign("other", payload), wantStatus: http.StatusUnauthorized},
		{name: "Error missing signature", wantStatus: http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			recorder := &refreshRecorder{refreshed: make(chan pullRequestRef, 1)}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhook", strings.NewReader(payload))
			req.Header.Set("X-Github-Event", "pull_request")
			req.Header.Set("X-Hub-Signature-256", c.signature)

			resp := httptest.NewRecorder()

			NewHandler(recorder, "secret").ServeHTTP(resp, req)

			assert.Equal(t, c.wantStatus, resp.Code)

			var refreshed []pullRequestRef

			for range c.wantRefresh {
				select {
				case ref := <-recorder.refreshed:
					refreshed = append(refreshed, ref)
				case <-time.After(time.Second):
				}
			}

			assert.Equal(t, c.wantRefresh, refreshed)
		})
	}
}

func TestPullRequestsIn(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		event   string
		payload string
		want    []pullRequestRef
	}{
		{
			name:    "Success comment on a pull request",
			event:   "issue_comment",
			payload: `{"repository":{"full_name":"acme/api"},"issue":{"number":3,"pull_request":{}}}`,
			want:    []pullRequestRef{{Repo: "acme/api", Number: 3}},
		},
		{
			name:    "Success comment on a plain issue names nothing",
			event:   "issue_comment",
			payload: `{"repository":{"full_name":"acme/api"},"issue":{"number":3}}`,
		},
		{
			name:    "Success check suite names every pull request",
			event:   "check_suite",
			payload: `{"repository":{"full_name":"acme/api"},"check_suite":{"pull_requests":[{"number":1},{"number":2}]}}`,
			want:    []pullRequestRef{{Repo: "acme/api", Number: 1}, {Repo: "acme/api", Number: 2}},
		},
		{
			name:    "Success unrelated event names nothing",
			event:   "push",
			payload: `{"repository":{"full_name":"acme/api"}}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got, err := pullRequestsIn(c.event, []byte(c.payload))
			assert.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}
