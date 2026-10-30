// Package webhook receives GitHub webhooks and refreshes the pull request
// each one is about.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	maxPayloadBytes = 25 << 20
	refreshTimeout  = time.Minute
)

var errBadSignature = errors.New("signature does not match")

// Refresher re-reads one pull request from GitHub.
type Refresher interface {
	Refresh(ctx context.Context, repo string, number int) error
}

// Handler verifies GitHub webhook deliveries and refreshes the pull request
// they concern in the background.
type Handler struct {
	refresher Refresher
	secret    []byte
}

// NewHandler returns a handler accepting deliveries signed with secret.
func NewHandler(refresher Refresher, secret string) *Handler {
	return &Handler{refresher: refresher, secret: []byte(secret)}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	payload, err := io.ReadAll(io.LimitReader(r.Body, maxPayloadBytes))
	if err != nil {
		http.Error(w, "couldn't read payload", http.StatusBadRequest)

		return
	}

	if err := verifySignature(h.secret, payload, r.Header.Get("X-Hub-Signature-256")); err != nil {
		slog.WarnContext(r.Context(), "rejected webhook delivery", "error", err,
			"delivery", r.Header.Get("X-Github-Delivery"))
		http.Error(w, "bad signature", http.StatusUnauthorized)

		return
	}

	targets, err := pullRequestsIn(r.Header.Get("X-Github-Event"), payload)
	if err != nil {
		http.Error(w, "couldn't parse payload", http.StatusBadRequest)

		return
	}

	ctx := context.WithoutCancel(r.Context())
	for _, target := range targets {
		go h.refresh(ctx, target)
	}

	w.WriteHeader(http.StatusAccepted)
}

func (h *Handler) refresh(ctx context.Context, target pullRequestRef) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()

	if err := h.refresher.Refresh(ctx, target.Repo, target.Number); err != nil {
		slog.ErrorContext(ctx, "couldn't refresh pull request from webhook", "error", err,
			"repo", target.Repo, "number", target.Number)
	}
}

func verifySignature(secret, payload []byte, header string) error {
	signature, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return errBadSignature
	}

	got, err := hex.DecodeString(signature)
	if err != nil {
		return errBadSignature
	}

	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)

	if !hmac.Equal(got, mac.Sum(nil)) {
		return errBadSignature
	}

	return nil
}

type pullRequestRef struct {
	Repo   string
	Number int
}

type payloadFields struct {
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest *struct {
		Number int `json:"number"`
	} `json:"pull_request"`
	Issue *struct {
		PullRequest *struct{} `json:"pull_request"`
		Number      int       `json:"number"`
	} `json:"issue"`
	CheckSuite *struct {
		PullRequests []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	} `json:"check_suite"`
}

// pullRequestsIn names the pull requests a delivery concerns. Events about
// anything else, including comments on plain issues, name none.
func pullRequestsIn(event string, payload []byte) ([]pullRequestRef, error) {
	var fields payloadFields
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, err
	}

	repo := fields.Repository.FullName
	switch {
	case event == "pull_request" || event == "pull_request_review" || event == "pull_request_review_comment":
		if fields.PullRequest != nil {
			return []pullRequestRef{{Repo: repo, Number: fields.PullRequest.Number}}, nil
		}
	case event == "issue_comment":
		if fields.Issue != nil && fields.Issue.PullRequest != nil {
			return []pullRequestRef{{Repo: repo, Number: fields.Issue.Number}}, nil
		}
	case event == "check_suite" && fields.CheckSuite != nil:
		refs := make([]pullRequestRef, 0, len(fields.CheckSuite.PullRequests))
		for _, pr := range fields.CheckSuite.PullRequests {
			refs = append(refs, pullRequestRef{Repo: repo, Number: pr.Number})
		}

		return refs, nil
	}

	return nil, nil
}
