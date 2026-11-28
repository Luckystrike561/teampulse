package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestLoad(t *testing.T) {
	configFile := writeFile(t, "teampulse.yaml", `
github:
  scope: org:acme
team:
  members:
    - ann
    - bob
  stuck_after: 36h
`)
	t.Setenv("TEAMPULSE_GITHUB_TOKEN", "")
	t.Setenv("TEAMPULSE_GITHUB_TOKEN_FILE", writeFile(t, "token", "secret-token\n"))
	t.Setenv("TEAMPULSE_SYNC_INTERVAL", "5m")

	cfg, err := Load(configFile)

	require.NoError(t, err)
	assert.Equal(t, "secret-token", cfg.GitHub.Token)
	assert.Equal(t, "org:acme", cfg.GitHub.Scope)
	assert.Equal(t, []string{"ann", "bob"}, cfg.Team.Members)
	assert.Equal(t, time.UTC, cfg.Team.Location)
	assert.Equal(t, 36*time.Hour, cfg.Team.StuckAfter)
	assert.Equal(t, 3, cfg.Team.QuietWorkingDays)
	assert.Equal(t, 5*time.Minute, cfg.Sync.Interval)
	assert.Equal(t, ":8080", cfg.Server.ListenAddress)
}

func TestLoad_errors(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr error
	}{
		{
			name:    "Error missing token",
			env:     map[string]string{"TEAMPULSE_GITHUB_SCOPE": "org:acme", "TEAMPULSE_GITHUB_TOKEN": ""},
			wantErr: errMissingSetting,
		},
		{
			name:    "Error missing scope",
			env:     map[string]string{"TEAMPULSE_GITHUB_TOKEN": "t", "TEAMPULSE_GITHUB_SCOPE": ""},
			wantErr: errMissingSetting,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for key, value := range c.env {
				t.Setenv(key, value)
			}

			_, err := Load("")

			assert.ErrorIs(t, err, c.wantErr)
		})
	}
}
