package github

import (
	"slices"
	"time"

	"github.com/Luckystrike561/teampulse/internal/model"
)

const timelineItemTypes = `[
    READY_FOR_REVIEW_EVENT, REVIEW_REQUESTED_EVENT, PULL_REQUEST_REVIEW,
    ISSUE_COMMENT, PULL_REQUEST_COMMIT, MERGED_EVENT
  ]`

const timelineFields = `
fragment TimelineFields on PullRequestTimelineItemsConnection {
  pageInfo { hasNextPage endCursor }
  nodes {
    __typename
    ... on Node { id }
    ... on ReadyForReviewEvent { createdAt actor { __typename login } }
    ... on ReviewRequestedEvent {
      createdAt
      actor { __typename login }
      requestedReviewer { __typename ... on User { login } ... on Bot { login } ... on Team { slug } }
    }
    ... on PullRequestReview {
      submittedAt
      state
      commit { oid }
      author { __typename login }
      comments(first: 50) { nodes { createdAt author { __typename login } } }
    }
    ... on IssueComment { createdAt author { __typename login } }
    ... on PullRequestCommit {
      commit { authoredDate author { user { __typename login } } }
    }
    ... on MergedEvent { createdAt actor { __typename login } }
  }
}`

const pullRequestFields = `
fragment PullRequestFields on PullRequest {
  id
  number
  title
  url
  state
  isDraft
  createdAt
  updatedAt
  mergedAt
  closedAt
  additions
  deletions
  changedFiles
  headRefOid
  repository { nameWithOwner }
  author { __typename login }
  reviewRequests(first: 20) {
    nodes { requestedReviewer { __typename ... on User { login } ... on Bot { login } ... on Team { slug } } }
  }
  commits(last: 1) {
    nodes { commit { statusCheckRollup { state } } }
  }
  timelineItems(first: 100, itemTypes: ` + timelineItemTypes + `) { ...TimelineFields }
}` + timelineFields

const searchPullRequestsQuery = `
query SearchPullRequests($query: String!, $first: Int!, $after: String) {
  search(query: $query, type: ISSUE, first: $first, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest { ...PullRequestFields } }
  }
}` + pullRequestFields

const getPullRequestQuery = `
query GetPullRequest($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) { ...PullRequestFields }
  }
}` + pullRequestFields

// listTimelineItemsQuery reads the items after the first 100, for one point
// per 100 items.
const listTimelineItemsQuery = `
query ListTimelineItems($id: ID!, $cursor: String!) {
  node(id: $id) {
    ... on PullRequest {
      timelineItems(first: 100, after: $cursor, itemTypes: ` + timelineItemTypes + `) { ...TimelineFields }
    }
  }
}` + timelineFields

// listPullRequestChecksQuery costs one point for up to 100 pull requests,
// the most GitHub accepts in one query, against one point for each pull
// request read in full.
const listPullRequestChecksQuery = `
query ListPullRequestChecks($ids: [ID!]!) {
  nodes(ids: $ids) {
    ... on PullRequest {
      id
      state
      commits(last: 1) {
        nodes { commit { statusCheckRollup { state } } }
      }
    }
  }
}`

type checksReply struct {
	Nodes []*checksNode `json:"nodes"`
}

type checksNode struct {
	ID      string     `json:"id"`
	State   string     `json:"state"`
	Commits headCommit `json:"commits"`
}

type headCommit struct {
	Nodes []struct {
		Commit struct {
			StatusCheckRollup *struct {
				State string `json:"state"`
			} `json:"statusCheckRollup"`
		} `json:"commit"`
	} `json:"nodes"`
}

type searchReply struct {
	Search struct {
		Nodes    []pullRequestNode `json:"nodes"`
		PageInfo struct {
			EndCursor   string `json:"endCursor"`
			HasNextPage bool   `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"search"`
}

type repositoryReply struct {
	Repository struct {
		PullRequest *pullRequestNode `json:"pullRequest"`
	} `json:"repository"`
}

type timelineReply struct {
	Node *struct {
		TimelineItems timelinePage `json:"timelineItems"`
	} `json:"node"`
}

type timelinePage struct {
	PageInfo struct {
		EndCursor   string `json:"endCursor"`
		HasNextPage bool   `json:"hasNextPage"`
	} `json:"pageInfo"`
	Nodes []timelineNode `json:"nodes"`
}

// appendPage adds the page after p. It leaves out the items p already
// holds, which GitHub returns again when the timeline changed in between.
func (p *timelinePage) appendPage(next timelinePage) {
	known := make(map[string]struct{}, len(p.Nodes))
	for _, item := range p.Nodes {
		known[item.ID] = struct{}{}
	}

	for _, item := range next.Nodes {
		if _, ok := known[item.ID]; !ok {
			p.Nodes = append(p.Nodes, item)
		}
	}

	p.PageInfo = next.PageInfo
}

type login struct {
	Typename string `json:"__typename"`
	Login    string `json:"login"`
}

type reviewer struct {
	Typename string `json:"__typename"`
	Login    string `json:"login"`
	Slug     string `json:"slug"`
}

func (r *reviewer) name() string {
	switch {
	case r == nil:
		return ""
	case r.Slug != "":
		return r.Slug
	default:
		return loginOf(&login{Typename: r.Typename, Login: r.Login})
	}
}

type pullRequestNode struct {
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	MergedAt   *time.Time `json:"mergedAt"`
	ClosedAt   *time.Time `json:"closedAt"`
	Author     *login     `json:"author"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	ReviewRequests struct {
		Nodes []struct {
			RequestedReviewer *reviewer `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Commits       headCommit   `json:"commits"`
	TimelineItems timelinePage `json:"timelineItems"`
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	URL           string       `json:"url"`
	State         string       `json:"state"`
	HeadRefOID    string       `json:"headRefOid"`
	Number        int          `json:"number"`
	Additions     int          `json:"additions"`
	Deletions     int          `json:"deletions"`
	ChangedFiles  int          `json:"changedFiles"`
	IsDraft       bool         `json:"isDraft"`
}

type timelineNode struct {
	CreatedAt         *time.Time `json:"createdAt"`
	SubmittedAt       *time.Time `json:"submittedAt"`
	Actor             *login     `json:"actor"`
	Author            *login     `json:"author"`
	RequestedReviewer *reviewer  `json:"requestedReviewer"`
	Comments          *struct {
		Nodes []struct {
			CreatedAt time.Time `json:"createdAt"`
			Author    *login    `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
	Commit *struct {
		OID          string    `json:"oid"`
		AuthoredDate time.Time `json:"authoredDate"`
		Author       *struct {
			User *login `json:"user"`
		} `json:"author"`
	} `json:"commit"`
	ID       string `json:"id"`
	Typename string `json:"__typename"`
	State    string `json:"state"`
}

// loginOf names bots the way REST payloads and webhooks do, with a "[bot]"
// suffix, since GraphQL reports a bot's login without it.
func loginOf(l *login) string {
	switch {
	case l == nil:
		return ""
	case l.Typename == "Bot":
		return l.Login + "[bot]"
	default:
		return l.Login
	}
}

func (n *pullRequestNode) toModel() *model.PullRequest {
	pr := &model.PullRequest{
		ID:           n.ID,
		Repo:         n.Repository.NameWithOwner,
		Number:       n.Number,
		Title:        n.Title,
		URL:          n.URL,
		Author:       loginOf(n.Author),
		CreatedAt:    n.CreatedAt,
		UpdatedAt:    n.UpdatedAt,
		Additions:    n.Additions,
		Deletions:    n.Deletions,
		ChangedFiles: n.ChangedFiles,
		IsDraft:      n.IsDraft,
		State:        stateOf(n.State),
		Checks:       n.Commits.checks(),

		HasUnreadEvents: n.TimelineItems.PageInfo.HasNextPage,
	}
	if n.MergedAt != nil {
		pr.MergedAt = *n.MergedAt
	}

	if n.ClosedAt != nil {
		pr.ClosedAt = *n.ClosedAt
	}

	for _, request := range n.ReviewRequests.Nodes {
		if name := request.RequestedReviewer.name(); name != "" {
			pr.PendingReviewers = append(pr.PendingReviewers, name)
		}
	}

	for _, item := range n.TimelineItems.Nodes {
		pr.Events = append(pr.Events, item.toEvents(n.HeadRefOID)...)
	}

	slices.SortStableFunc(pr.Events, func(a, b model.Event) int { return a.At.Compare(b.At) })
	pr.ReadyAt = readyAt(pr)

	return pr
}

func stateOf(state string) model.PullRequestState {
	switch state {
	case "OPEN":
		return model.PullRequestStateOpen
	case "MERGED":
		return model.PullRequestStateMerged
	case "CLOSED":
		return model.PullRequestStateClosed
	default:
		return model.PullRequestStateUnspecified
	}
}

func (c *headCommit) checks() model.CheckState {
	if len(c.Nodes) == 0 || c.Nodes[0].Commit.StatusCheckRollup == nil {
		return model.CheckStateUnspecified
	}

	switch c.Nodes[0].Commit.StatusCheckRollup.State {
	case "SUCCESS":
		return model.CheckStateSuccess
	case "FAILURE", "ERROR":
		return model.CheckStateFailure
	case "PENDING", "EXPECTED":
		return model.CheckStatePending
	default:
		return model.CheckStateUnspecified
	}
}

// readyAt is the first ready-for-review event of a pull request opened as
// a draft, or its creation when it was opened ready. The timeline keeps no
// "converted to draft" history for drafts still open, so an open draft
// without a ready event has not been ready yet.
func readyAt(pr *model.PullRequest) time.Time {
	for _, event := range pr.Events {
		if event.Kind == model.EventKindReadyForReview {
			return event.At
		}
	}

	if pr.IsDraft {
		return time.Time{}
	}

	return pr.CreatedAt
}

func at(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}

	return *t
}

func (t *timelineNode) toEvents(head string) []model.Event {
	switch t.Typename {
	case "ReadyForReviewEvent":
		return []model.Event{{Kind: model.EventKindReadyForReview, At: at(t.CreatedAt), Actor: loginOf(t.Actor)}}
	case "ReviewRequestedEvent":
		return []model.Event{{
			Kind:    model.EventKindReviewRequested,
			At:      at(t.CreatedAt),
			Actor:   loginOf(t.Actor),
			Subject: t.RequestedReviewer.name(),
		}}
	case "PullRequestReview":
		return t.reviewEvents(head)
	case "IssueComment":
		return []model.Event{{Kind: model.EventKindComment, At: at(t.CreatedAt), Actor: loginOf(t.Author)}}
	case "PullRequestCommit":
		if t.Commit == nil || t.Commit.Author == nil {
			return nil
		}

		return []model.Event{{
			Kind:  model.EventKindCommit,
			At:    t.Commit.AuthoredDate,
			Actor: loginOf(t.Commit.Author.User),
		}}
	case "MergedEvent":
		return []model.Event{{Kind: model.EventKindMerged, At: at(t.CreatedAt), Actor: loginOf(t.Actor)}}
	default:
		return nil
	}
}

// reviewedCode compares commits rather than dates, which an amend, a rebase
// or a late push leaves older than the review. GitHub keeps a review on the
// commit it was made on, and reports none once that commit is gone.
func (t *timelineNode) reviewedCode(head string) model.ReviewedCode {
	if t.Commit != nil && t.Commit.OID == head {
		return model.ReviewedCodeCurrent
	}

	return model.ReviewedCodeOutdated
}

// reviewEvents leaves out pending reviews, which have no submission time
// and are only visible to their author.
func (t *timelineNode) reviewEvents(head string) []model.Event {
	if t.SubmittedAt == nil {
		return nil
	}

	events := []model.Event{{
		Kind:         model.EventKindReviewed,
		At:           *t.SubmittedAt,
		Actor:        loginOf(t.Author),
		Subject:      t.State,
		ReviewedCode: t.reviewedCode(head),
	}}
	if t.Comments != nil {
		for _, comment := range t.Comments.Nodes {
			events = append(events, model.Event{
				Kind:  model.EventKindReviewComment,
				At:    comment.CreatedAt,
				Actor: loginOf(comment.Author),
			})
		}
	}

	return events
}
