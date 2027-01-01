package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	fakeToken = "fictional-github-token"
	fakeOwner = "fictional-orchard"

	timelinePageSize = 100
)

var queryName = regexp.MustCompile(`query (\w+)`)

type jsonObject map[string]any

// fakePullRequest is a pull request as GitHub would hold it.
type fakePullRequest struct {
	openedAt  time.Time
	updatedAt time.Time
	mergedAt  time.Time
	repo      string
	title     string
	author    string
	checks    string
	head      string
	reviewers []string
	timeline  []jsonObject
	number    int
}

type fakeQuery struct {
	Query     string `json:"query"`
	Variables struct {
		Query  string   `json:"query"`
		Owner  string   `json:"owner"`
		Name   string   `json:"name"`
		ID     string   `json:"id"`
		Cursor string   `json:"cursor"`
		IDs    []string `json:"ids"`
		Number int      `json:"number"`
	} `json:"variables"`
}

// fakeGitHub is a GraphQL API answering teampulse's queries from pull
// requests a test can change. It is safe for concurrent use.
type fakeGitHub struct {
	server *httptest.Server
	outage http.HandlerFunc
	// timelineOutage answers the queries for the rest of the timeline of the
	// pull request with that ID, unless it returns nil.
	timelineOutage func(id string) http.HandlerFunc
	pullRequests   []*fakePullRequest
	queries        []string
	refetched      []int
	checksRead     []string
	mu             sync.Mutex
}

func newFakeGitHub(t *testing.T, pullRequests ...*fakePullRequest) *fakeGitHub {
	t.Helper()

	github := &fakeGitHub{pullRequests: pullRequests}
	github.server = httptest.NewServer(github)
	t.Cleanup(github.server.Close)

	return github
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+fakeToken {
		http.Error(w, "bad credentials", http.StatusUnauthorized)

		return
	}

	var query fakeQuery
	if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	if outage := g.receive(query); outage != nil {
		outage(w, r)

		return
	}

	reply := jsonObject{}

	data, err := g.answer(query)
	if err != nil {
		reply["errors"] = []jsonObject{{"message": err.Error()}}
	} else {
		reply["data"] = data
	}

	body, err := json.Marshal(reply)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	_, _ = w.Write(body) // fails only once teampulse hung up, and then nobody reads it
}

// updatePullRequest changes a pull request now, as someone using GitHub would.
func (g *fakeGitHub) updatePullRequest(number int, change func(*fakePullRequest)) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, pr := range g.pullRequests {
		if pr.number == number {
			change(pr)
			pr.updatedAt = time.Now()
		}
	}
}

// finishChecks changes the CI status of a pull request without touching its
// updated date, as GitHub does when a check finishes.
func (g *fakeGitHub) finishChecks(number int, checks string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, pr := range g.pullRequests {
		if pr.number == number {
			pr.checks = checks
		}
	}
}

// breakWith makes outage answer every query from now on.
func (g *fakeGitHub) breakWith(outage http.HandlerFunc) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.outage = outage
}

// breakTimelinesWith makes outage choose what answers the queries for the
// rest of a timeline from now on. Nil ends the outage.
func (g *fakeGitHub) breakTimelinesWith(outage func(id string) http.HandlerFunc) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.timelineOutage = outage
}

// takeQueries lists the names of the queries received since the last call.
func (g *fakeGitHub) takeQueries() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	taken := g.queries
	g.queries = nil

	return taken
}

// listRefetched lists the numbers of the pull requests read one by one,
// after a webhook delivery or because their timeline is not stored whole.
func (g *fakeGitHub) listRefetched() []int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return slices.Clone(g.refetched)
}

// listChecksRead lists the IDs of the pull requests only the CI status of
// was asked for.
func (g *fakeGitHub) listChecksRead() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	return slices.Clone(g.checksRead)
}

// receive records query and returns what answers it during an outage.
func (g *fakeGitHub) receive(query fakeQuery) http.HandlerFunc {
	g.mu.Lock()
	defer g.mu.Unlock()

	name := queryName.FindStringSubmatch(query.Query)[1]
	g.queries = append(g.queries, name)

	if name == "ListTimelineItems" && g.timelineOutage != nil {
		return g.timelineOutage(query.Variables.ID)
	}

	return g.outage
}

func (g *fakeGitHub) answer(query fakeQuery) (jsonObject, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	switch {
	case strings.Contains(query.Query, "query CountPullRequests("):
		found, err := g.search(query.Variables.Query)

		return jsonObject{"search": jsonObject{"issueCount": len(found)}}, err
	case strings.Contains(query.Query, "query SearchPullRequests("):
		found, err := g.search(query.Variables.Query)

		return jsonObject{"search": jsonObject{"pageInfo": jsonObject{"hasNextPage": false}, "nodes": found}}, err
	case strings.Contains(query.Query, "query GetPullRequest("):
		g.refetched = append(g.refetched, query.Variables.Number)

		return jsonObject{"repository": jsonObject{"pullRequest": g.find(
			query.Variables.Owner+"/"+query.Variables.Name, query.Variables.Number)}}, nil
	case strings.Contains(query.Query, "query ListPullRequestChecks("):
		g.checksRead = append(g.checksRead, query.Variables.IDs...)

		return jsonObject{"nodes": g.findByID(query.Variables.IDs)}, nil
	case strings.Contains(query.Query, "query ListTimelineItems("):
		return g.timelineAfter(query.Variables.ID, query.Variables.Cursor)
	default:
		return nil, fmt.Errorf("couldn't answer unexpected query %q", query.Query)
	}
}

// search applies the qualifiers of a search the way GitHub does, both ends
// of the updated range included.
func (g *fakeGitHub) search(search string) ([]jsonObject, error) {
	var owner, from, to string
	if _, err := fmt.Sscanf(strings.ReplaceAll(search, "..", " "), "is:pr org:%s updated:%s %s",
		&owner, &from, &to); err != nil {
		return nil, fmt.Errorf("couldn't parse search %q: %w", search, err)
	}

	found := []jsonObject{}

	for _, pr := range g.pullRequests {
		updatedAt := timestamp(pr.updatedAt)
		if strings.HasPrefix(pr.repo, owner+"/") && from <= updatedAt && updatedAt <= to {
			found = append(found, pr.toGraphQL())
		}
	}

	return found, nil
}

func (g *fakeGitHub) find(repo string, number int) jsonObject {
	for _, pr := range g.pullRequests {
		if pr.repo == repo && pr.number == number {
			return pr.toGraphQL()
		}
	}

	return nil
}

// findByID answers in the order of ids, null for the ones it does not hold.
func (g *fakeGitHub) findByID(ids []string) []jsonObject {
	found := make([]jsonObject, len(ids))

	for _, pr := range g.pullRequests {
		if i := slices.Index(ids, pr.id()); i >= 0 {
			found[i] = pr.toGraphQL()
		}
	}

	return found
}

func (g *fakeGitHub) timelineAfter(id, cursor string) (jsonObject, error) {
	start, err := strconv.Atoi(cursor)
	if err != nil {
		return nil, fmt.Errorf("couldn't parse cursor %q: %w", cursor, err)
	}

	for _, pr := range g.pullRequests {
		if pr.id() == id {
			return jsonObject{"node": jsonObject{"timelineItems": pr.timelinePage(start)}}, nil
		}
	}

	return jsonObject{"node": nil}, nil
}

// timelinePage returns at most timelinePageSize items from start on.
func (p *fakePullRequest) timelinePage(start int) jsonObject {
	end := min(start+timelinePageSize, len(p.timeline))
	nodes := make([]jsonObject, 0, end-start)

	for i, item := range p.timeline[start:end] {
		node := maps.Clone(item)
		node["id"] = fmt.Sprintf("%s_item_%d", p.id(), start+i)
		nodes = append(nodes, node)
	}

	return jsonObject{
		"pageInfo": jsonObject{"hasNextPage": end < len(p.timeline), "endCursor": strconv.Itoa(end)},
		"nodes":    nodes,
	}
}

func (p *fakePullRequest) id() string {
	return fmt.Sprintf("PR_%d", p.number)
}

func (p *fakePullRequest) toGraphQL() jsonObject {
	requests := make([]jsonObject, 0, len(p.reviewers))
	for _, login := range p.reviewers {
		requests = append(requests, jsonObject{"requestedReviewer": userOf(login)})
	}

	pr := jsonObject{
		"id":             p.id(),
		"number":         p.number,
		"title":          p.title,
		"url":            fmt.Sprintf("https://github.com/%s/pull/%d", p.repo, p.number),
		"state":          "OPEN",
		"isDraft":        false,
		"createdAt":      timestamp(p.openedAt),
		"updatedAt":      timestamp(p.updatedAt),
		"mergedAt":       nil,
		"closedAt":       nil,
		"additions":      40,
		"deletions":      2,
		"changedFiles":   3,
		"headRefOid":     p.head,
		"repository":     jsonObject{"nameWithOwner": p.repo},
		"author":         userOf(p.author),
		"reviewRequests": jsonObject{"nodes": requests},
		"commits": jsonObject{"nodes": []jsonObject{
			{"commit": jsonObject{"statusCheckRollup": jsonObject{"state": p.checks}}},
		}},
		"timelineItems": p.timelinePage(0),
	}
	if !p.mergedAt.IsZero() {
		pr["state"] = "MERGED"
		pr["mergedAt"] = timestamp(p.mergedAt)
		pr["closedAt"] = timestamp(p.mergedAt)
	}

	return pr
}

func commitBy(login string, at time.Time) jsonObject {
	return jsonObject{"__typename": "PullRequestCommit", "commit": jsonObject{
		"authoredDate": timestamp(at), "author": jsonObject{"user": userOf(login)},
	}}
}

func reviewRequestBy(login, reviewer string, at time.Time) jsonObject {
	return jsonObject{
		"__typename": "ReviewRequestedEvent", "createdAt": timestamp(at),
		"actor": userOf(login), "requestedReviewer": userOf(reviewer),
	}
}

func reviewBy(login, state, commit string, at time.Time) jsonObject {
	return jsonObject{
		"__typename": "PullRequestReview", "submittedAt": timestamp(at),
		"state": state, "commit": jsonObject{"oid": commit},
		"author": userOf(login), "comments": jsonObject{"nodes": []jsonObject{}},
	}
}

func mergeBy(login string, at time.Time) jsonObject {
	return jsonObject{"__typename": "MergedEvent", "createdAt": timestamp(at), "actor": userOf(login)}
}

func userOf(login string) jsonObject {
	return jsonObject{"__typename": "User", "login": login}
}

// timestamp formats t like GitHub does, to the second and in UTC.
func timestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
