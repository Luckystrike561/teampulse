package github

import (
	"context"
	"slices"
	"strings"
)

const viewerScopesQuery = `
query ViewerScopes($after: String) {
  viewer {
    login
    organizations(first: 100) { nodes { login } }
    repositories(
      first: 100, after: $after,
      affiliations: [OWNER, COLLABORATOR, ORGANIZATION_MEMBER],
      ownerAffiliations: [OWNER, COLLABORATOR, ORGANIZATION_MEMBER]
    ) {
      pageInfo { hasNextPage endCursor }
      nodes { nameWithOwner }
    }
  }
}`

type viewerReply struct {
	Viewer struct {
		Login         string `json:"login"`
		Organizations struct {
			Nodes []struct {
				Login string `json:"login"`
			} `json:"nodes"`
		} `json:"organizations"`
		Repositories struct {
			PageInfo struct {
				EndCursor   string `json:"endCursor"`
				HasNextPage bool   `json:"hasNextPage"`
			} `json:"pageInfo"`
			Nodes []struct {
				NameWithOwner string `json:"nameWithOwner"`
			} `json:"nodes"`
		} `json:"repositories"`
	} `json:"viewer"`
}

// ListViewerScopes lists the search qualifiers covering every repository the
// token's user can reach: the user, each organization they belong to, then
// each other repository they own or collaborate on, one "repo:" qualifier
// per repository.
func (c *Client) ListViewerScopes(ctx context.Context) ([]string, error) {
	var (
		viewer string
		orgs   []string
		repos  []string
		cursor *string
	)

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var reply viewerReply
		if err := c.do(ctx, viewerScopesQuery, map[string]any{"after": cursor}, &reply); err != nil {
			return nil, err
		}

		viewer = reply.Viewer.Login

		orgs = orgs[:0]
		for _, org := range reply.Viewer.Organizations.Nodes {
			orgs = append(orgs, org.Login)
		}

		for _, repo := range reply.Viewer.Repositories.Nodes {
			repos = append(repos, repo.NameWithOwner)
		}

		if !reply.Viewer.Repositories.PageInfo.HasNextPage {
			break
		}

		cursor = &reply.Viewer.Repositories.PageInfo.EndCursor
	}

	return viewerScopes(viewer, orgs, repos), nil
}

func viewerScopes(viewer string, orgs, repos []string) []string {
	slices.SortFunc(orgs, strings.Compare)
	orgs = slices.Compact(orgs)

	scopes := make([]string, 0, 1+len(orgs)+len(repos))
	scopes = append(scopes, "user:"+viewer)

	for _, org := range orgs {
		scopes = append(scopes, "org:"+org)
	}

	slices.SortFunc(repos, strings.Compare)

	covered := append([]string{viewer}, orgs...)

	for _, repo := range slices.Compact(repos) {
		owner, _, _ := strings.Cut(repo, "/")
		if !slices.ContainsFunc(covered, func(login string) bool { return strings.EqualFold(login, owner) }) {
			scopes = append(scopes, "repo:"+repo)
		}
	}

	return scopes
}
