package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadValidDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := Load(MapLookup(map[string]string{
		"MINIFLUX_BASE_URL":  "https://rss.example.com/",
		"MINIFLUX_API_TOKEN": "mf-secret-token",
		"DISCORD_BOT_TOKEN":  "discord-secret-token",
		"DISCORD_CHANNEL_ID": "123456789012345678",
	}))
	if err != nil {
		t.Fatalf("Load returned unexpected error: %v", err)
	}

	if cfg.MinifluxBaseURL != "https://rss.example.com" {
		t.Errorf("MinifluxBaseURL = %q, want %q", cfg.MinifluxBaseURL, "https://rss.example.com")
	}
	if cfg.CronSchedule != DefaultCronSchedule {
		t.Errorf("CronSchedule = %q, want %q", cfg.CronSchedule, DefaultCronSchedule)
	}
	if cfg.CronTimezone.String() != "UTC" {
		t.Errorf("CronTimezone = %q, want UTC", cfg.CronTimezone)
	}
	if !cfg.MinifluxMarkAsRead {
		t.Error("expected MinifluxMarkAsRead default to be true")
	}
	if !cfg.RunOnStartup {
		t.Error("expected RunOnStartup default to be true")
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want INFO", cfg.LogLevel)
	}
}

func TestLoadSecretFilesAndOverrides(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mfTokenFile := filepath.Join(dir, "mf_token")
	dcTokenFile := filepath.Join(dir, "dc_token")

	if err := os.WriteFile(mfTokenFile, []byte("file-mf-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dcTokenFile, []byte("  file-dc-token\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(MapLookup(map[string]string{
		"MINIFLUX_BASE_URL":         "https://rss.example.org",
		"MINIFLUX_API_TOKEN_FILE":   mfTokenFile,
		"MINIFLUX_CATEGORY_ID":      "7",
		"MINIFLUX_FEED_ID":          "42",
		"MINIFLUX_BATCH_LIMIT":      "25",
		"MINIFLUX_MARK_AS_READ":     "false",
		"DISCORD_BOT_TOKEN_FILE":    dcTokenFile,
		"DISCORD_CHANNEL_ID":        "987654321098765432",
		"DISCORD_POST_DELAY":        "100ms",
		"CRON_SCHEDULE":             "0 */2 * * *",
		"CRON_TIMEZONE":             "Europe/London",
		"RUN_ON_STARTUP":            "false",
		"RUN_ONCE":                  "true",
		"METRICS_LISTEN_ADDR":       "127.0.0.1:9999",
		"HTTP_TIMEOUT":              "20s",
		"OG_MAX_BODY_BYTES":         "1048576",
		"OG_ALLOW_PRIVATE_NETWORKS": "true",
		"LOG_LEVEL":                 "debug",
		"LOG_FORMAT":                "json",
	}))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.MinifluxAPIToken != "file-mf-token" {
		t.Errorf("MinifluxAPIToken = %q, want file-mf-token", cfg.MinifluxAPIToken)
	}
	if cfg.DiscordBotToken != "file-dc-token" {
		t.Errorf("DiscordBotToken = %q, want file-dc-token", cfg.DiscordBotToken)
	}
	if cfg.MinifluxCategoryID != 7 || cfg.MinifluxFeedID != 42 || cfg.MinifluxBatchLimit != 25 {
		t.Errorf("unexpected Miniflux filter settings: %+v", cfg)
	}
	if cfg.MinifluxMarkAsRead {
		t.Error("expected MinifluxMarkAsRead = false")
	}
	if cfg.DiscordPostDelay != 100*time.Millisecond {
		t.Errorf("DiscordPostDelay = %v, want 100ms", cfg.DiscordPostDelay)
	}
	if cfg.CronTimezone.String() != "Europe/London" {
		t.Errorf("CronTimezone = %s, want Europe/London", cfg.CronTimezone)
	}
	if cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "json" {
		t.Errorf("unexpected logging config: level=%v format=%q", cfg.LogLevel, cfg.LogFormat)
	}

	// Ensure LogAttrs never exposes raw secrets.
	for _, item := range cfg.LogAttrs() {
		attr, ok := item.(slog.Attr)
		if !ok {
			continue
		}
		if strings.Contains(attr.Value.String(), "file-mf-token") || strings.Contains(attr.Value.String(), "file-dc-token") {
			t.Fatalf("LogAttrs leaked secret in attribute %s", attr.Key)
		}
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		env     map[string]string
		wantSub string
	}{
		{
			name:    "missing required vars",
			env:     map[string]string{},
			wantSub: "MINIFLUX_BASE_URL is required",
		},
		{
			name: "invalid URL scheme",
			env: map[string]string{
				"MINIFLUX_BASE_URL":  "ftp://rss.example.com",
				"MINIFLUX_API_TOKEN": "tok",
				"DISCORD_BOT_TOKEN":  "dtok",
				"DISCORD_CHANNEL_ID": "123",
			},
			wantSub: "unsupported URL scheme",
		},
		{
			name: "embedded URL credentials rejected",
			env: map[string]string{
				"MINIFLUX_BASE_URL":  "https://user:pass@rss.example.com",
				"MINIFLUX_API_TOKEN": "tok",
				"DISCORD_BOT_TOKEN":  "dtok",
				"DISCORD_CHANNEL_ID": "123",
			},
			wantSub: "embedded URL credentials",
		},
		{
			name: "both direct and _FILE secret set",
			env: map[string]string{
				"MINIFLUX_BASE_URL":       "https://rss.example.com",
				"MINIFLUX_API_TOKEN":      "tok",
				"MINIFLUX_API_TOKEN_FILE": "/nonexistent",
				"DISCORD_BOT_TOKEN":       "dtok",
				"DISCORD_CHANNEL_ID":      "123",
			},
			wantSub: "cannot set both MINIFLUX_API_TOKEN and MINIFLUX_API_TOKEN_FILE",
		},
		{
			name: "invalid cron expression",
			env: map[string]string{
				"MINIFLUX_BASE_URL":  "https://rss.example.com",
				"MINIFLUX_API_TOKEN": "tok",
				"DISCORD_BOT_TOKEN":  "dtok",
				"DISCORD_CHANNEL_ID": "123",
				"CRON_SCHEDULE":      "not-a-cron",
			},
			wantSub: "CRON_SCHEDULE",
		},
		{
			name: "non-numeric channel ID",
			env: map[string]string{
				"MINIFLUX_BASE_URL":  "https://rss.example.com",
				"MINIFLUX_API_TOKEN": "tok",
				"DISCORD_BOT_TOKEN":  "dtok",
				"DISCORD_CHANNEL_ID": "#general",
			},
			wantSub: "DISCORD_CHANNEL_ID",
		},
		{
			name: "invalid log format",
			env: map[string]string{
				"MINIFLUX_BASE_URL":  "https://rss.example.com",
				"MINIFLUX_API_TOKEN": "tok",
				"DISCORD_BOT_TOKEN":  "dtok",
				"DISCORD_CHANNEL_ID": "123",
				"LOG_FORMAT":         "yaml",
			},
			wantSub: "LOG_FORMAT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(MapLookup(tc.env))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q did not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestDryRunAllowsOmittingDiscordCredentials(t *testing.T) {
	t.Parallel()

	cfg, err := Load(MapLookup(map[string]string{
		"MINIFLUX_BASE_URL": "https://rss.example.com",
		"MINIFLUX_USERNAME": "reader",
		"MINIFLUX_PASSWORD": "hunter2",
		"DRY_RUN":           "true",
	}))
	if err != nil {
		t.Fatalf("unexpected error in DRY_RUN mode: %v", err)
	}
	if !cfg.DryRun {
		t.Error("expected DryRun = true")
	}
}
