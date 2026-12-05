// Package config loads teampulse's settings from an optional YAML file and
// TEAMPULSE_* environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config is every setting teampulse reads.
type Config struct {
	GitHub   GitHubConfig   `mapstructure:"github"`
	Team     TeamConfig     `mapstructure:"team"`
	Sync     SyncConfig     `mapstructure:"sync"`
	Server   ServerConfig   `mapstructure:"server"`
	Database DatabaseConfig `mapstructure:"database"`
}

// ScopeViewer is the github.scope value that syncs every repository the
// token's user can reach, instead of a fixed set of search qualifiers.
const ScopeViewer = "viewer"

// maxReservePercent leaves teampulse at least a tenth of the budget, so a
// sync can still make progress.
const maxReservePercent = 90

// GitHubConfig says what to read from GitHub and with which credentials.
type GitHubConfig struct {
	Token     string `mapstructure:"token"`      // TEAMPULSE_GITHUB_TOKEN or TEAMPULSE_GITHUB_TOKEN_FILE, required
	TokenFile string `mapstructure:"token_file"` // default: none
	Endpoint  string `mapstructure:"endpoint"`   // default: "https://api.github.com/graphql"
	// Scope holds search qualifiers selecting the pull requests, such as
	// "org:acme" or "repo:acme/api repo:acme/web", or the literal "viewer"
	// for every repository the token's user owns, collaborates on or reaches
	// through an organization. Required.
	Scope string `mapstructure:"scope"`
	// RateLimitReservePercent is the share of the token's GraphQL points
	// teampulse leaves to the other tools using the same account: below it,
	// the sync pauses until GitHub resets the budget. Default: 50.
	RateLimitReservePercent int `mapstructure:"rate_limit_reserve_percent"`
}

// TeamConfig says who is tracked and when someone needs attention.
type TeamConfig struct {
	// Members are the GitHub logins tracked. Default: everyone active in scope.
	Members          []string      `mapstructure:"members"`
	QuietWorkingDays int           `mapstructure:"quiet_working_days"` // default: 3
	StuckAfter       time.Duration `mapstructure:"stuck_after"`        // default: 24h
	// TimeZone is the IANA zone working hours are judged in. Default: "UTC".
	TimeZone string `mapstructure:"time_zone"`
	// Location is TimeZone, loaded by Load.
	Location *time.Location `mapstructure:"-"`
}

// SyncConfig says how often and how far back GitHub is read.
type SyncConfig struct {
	Interval    time.Duration `mapstructure:"interval"`     // default: 15m
	HistoryDays int           `mapstructure:"history_days"` // default: 90
}

// ServerConfig configures the web server.
type ServerConfig struct {
	ListenAddress string `mapstructure:"listen_address"` // default: ":8080"
	// WebhookSecret enables POST /webhook when set. Default: disabled.
	WebhookSecret     string `mapstructure:"webhook_secret"`
	WebhookSecretFile string `mapstructure:"webhook_secret_file"` // default: none
	// MCPToken, when set, is the bearer token /mcp requires. Default: none,
	// so /mcp is as open as the pages.
	MCPToken     string `mapstructure:"mcp_token"`
	MCPTokenFile string `mapstructure:"mcp_token_file"` // default: none
}

// DatabaseConfig locates the SQLite database.
type DatabaseConfig struct {
	Path string `mapstructure:"path"` // default: "teampulse.db"
}

var errMissingSetting = errors.New("missing required setting")

// Load reads path when it is not empty, then overrides it with environment
// variables, and validates the result.
func Load(path string) (*Config, error) {
	v := viper.New()
	setDefaults(v)
	v.SetEnvPrefix("TEAMPULSE")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if path != "" {
		v.SetConfigFile(path)

		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("couldn't read config file %s: %w", path, err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("couldn't decode config: %w", err)
	}

	if err := resolveSecrets(&cfg); err != nil {
		return nil, err
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	location, err := time.LoadLocation(cfg.Team.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("couldn't use team.time_zone %q: %w", cfg.Team.TimeZone, err)
	}

	cfg.Team.Location = location

	return &cfg, nil
}

// setDefaults also registers every key, which AutomaticEnv needs to see
// the environment variable of a key Unmarshal asks for.
func setDefaults(v *viper.Viper) {
	v.SetDefault("github.token", "")
	v.SetDefault("github.token_file", "")
	v.SetDefault("github.endpoint", "https://api.github.com/graphql")
	v.SetDefault("github.scope", "")
	v.SetDefault("github.rate_limit_reserve_percent", 50)
	v.SetDefault("team.members", []string{})
	v.SetDefault("team.quiet_working_days", 3)
	v.SetDefault("team.stuck_after", 24*time.Hour)
	v.SetDefault("team.time_zone", "UTC")
	v.SetDefault("sync.interval", 15*time.Minute)
	v.SetDefault("sync.history_days", 90)
	v.SetDefault("server.listen_address", ":8080")
	v.SetDefault("server.webhook_secret", "")
	v.SetDefault("server.webhook_secret_file", "")
	v.SetDefault("server.mcp_token", "")
	v.SetDefault("server.mcp_token_file", "")
	v.SetDefault("database.path", "teampulse.db")
}

func resolveSecrets(cfg *Config) error {
	token, err := secretFrom(cfg.GitHub.Token, cfg.GitHub.TokenFile)
	if err != nil {
		return fmt.Errorf("couldn't read GitHub token: %w", err)
	}

	secret, err := secretFrom(cfg.Server.WebhookSecret, cfg.Server.WebhookSecretFile)
	if err != nil {
		return fmt.Errorf("couldn't read webhook secret: %w", err)
	}

	mcpToken, err := secretFrom(cfg.Server.MCPToken, cfg.Server.MCPTokenFile)
	if err != nil {
		return fmt.Errorf("couldn't read MCP token: %w", err)
	}

	cfg.GitHub.Token = token
	cfg.Server.WebhookSecret = secret
	cfg.Server.MCPToken = mcpToken

	return nil
}

func secretFrom(value, file string) (string, error) {
	if value != "" || file == "" {
		return value, nil
	}

	content, err := os.ReadFile(file) //nolint:gosec // reading the operator-chosen secret file is the point
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(content)), nil
}

func (c *Config) validate() error {
	switch {
	case c.GitHub.Token == "":
		return fmt.Errorf("%w: TEAMPULSE_GITHUB_TOKEN or TEAMPULSE_GITHUB_TOKEN_FILE", errMissingSetting)
	case strings.TrimSpace(c.GitHub.Scope) == "":
		return fmt.Errorf("%w: TEAMPULSE_GITHUB_SCOPE, such as \"org:acme\"", errMissingSetting)
	case c.Team.QuietWorkingDays < 1:
		return fmt.Errorf("couldn't use team.quiet_working_days %d: want at least 1", c.Team.QuietWorkingDays)
	case c.Sync.Interval < time.Minute:
		return fmt.Errorf("couldn't use sync.interval %s: want at least 1m", c.Sync.Interval)
	case c.GitHub.RateLimitReservePercent < 0 || c.GitHub.RateLimitReservePercent > maxReservePercent:
		return fmt.Errorf("couldn't use github.rate_limit_reserve_percent %d: want 0 to %d",
			c.GitHub.RateLimitReservePercent, maxReservePercent)
	case c.Sync.HistoryDays < 1:
		return fmt.Errorf("couldn't use sync.history_days %d: want at least 1", c.Sync.HistoryDays)
	}

	return nil
}
