package mcpserver

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Luckystrike561/teampulse/internal/model"
)

func TestServer_trendToolsNeedTheWholeWindowBefore(t *testing.T) {
	t.Parallel()

	tools := map[string]map[string]any{
		"list_contributors": {"window_days": 30},
		"get_person":        {"window_days": 30, "login": "bob"},
	}

	cases := []struct {
		name        string
		pullRequest storedPullRequests
		days        int
		want        bool
	}{
		{name: "Success covered", pullRequest: fixturePullRequests(), days: 60, want: true},
		{name: "Success covered without activity", pullRequest: fixturePullRequests()[:2], days: 60, want: true},
		{name: "Success covered without any contributor", days: 60, want: true},
		{name: "Success one day short", pullRequest: fixturePullRequests(), days: 59},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			session := connectTo(t, storeWithHistory{
				storedPullRequests: c.pullRequest,
				ranges:             []model.SyncedRange{{From: now.AddDate(0, 0, -c.days), To: now, IsCaughtUp: true}},
			}, &idleSyncer{})

			for tool, arguments := range tools {
				result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
				require.NoError(t, err)
				require.False(t, result.IsError, "content: %v", result.Content)

				output := structured[map[string]any](t, result)
				_, hasPrevious := output["previous"]
				assert.Equal(t, c.want, output["has_enough_history"], tool)
				assert.Equal(t, c.want, hasPrevious, tool)
			}
		})
	}
}
