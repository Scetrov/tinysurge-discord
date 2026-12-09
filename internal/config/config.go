package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	DefaultDiscordAPIBaseURL = "https://discord.com/api/v10"
	DefaultCronSchedule      = "*/5 * * * *"
	DefaultCronTimezone      = "UTC"
	DefaultMetricsListenAddr = ":9102"
	DefaultHTTPTimeout       = 15 * time.Second
	DefaultDiscordPostDelay  = 250 * time.Millisecond
	DefaultMinifluxBatch     = 50
	DefaultOGMaxBodyBytes    = 2 * 1024 * 1024 // 2 MiB
	DefaultUserAgent         = "tinysurge-discord (+https://github.com/Scetrov/tinysurge-discord)"
)

// LookupFunc looks up an environment variable by name, matching os.LookupEnv.
type LookupFunc func(key string) (string, bool)

// MapLookup adapts a static map into a LookupFunc for deterministic testing.
func MapLookup(values map[string]string) LookupFunc {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

// CronParser parses standard 5-field cron expressions as well as descriptors (@hourly, @every 5m).
var CronParser = cron.NewParser(
	cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

// Config holds validated runtime configuration loaded from environment variables.
type Config struct {
	MinifluxBaseURL    string
	MinifluxAPIToken   string
	MinifluxUsername   string
	MinifluxPassword   string
	MinifluxCategoryID int64
	MinifluxFeedID     int64
	MinifluxBatchLimit int
	MinifluxMarkAsRead bool

	DiscordBotToken   string
	DiscordChannelID  string
	DiscordAPIBaseURL string
	DiscordPostDelay  time.Duration

	CronSchedule string
	CronTimezone *time.Location
	RunOnStartup bool
	RunOnce      bool
	DryRun       bool

	MetricsListenAddr string
	HTTPTimeout       time.Duration

	OGMaxBodyBytes         int64
	OGAllowPrivateNetworks bool
	UserAgent              string

	LogLevel  slog.Level
	LogFormat string
}

// LoadFromEnv loads and validates configuration from the process environment.
func LoadFromEnv() (Config, error) {
	return Load(os.LookupEnv)
}

// Load reads and validates configuration using the supplied lookup function.
func Load(lookup LookupFunc) (Config, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}

	var errs []error
	cfg := Config{
		MinifluxBatchLimit: DefaultMinifluxBatch,
		MinifluxMarkAsRead: true,
		DiscordAPIBaseURL:  DefaultDiscordAPIBaseURL,
		DiscordPostDelay:   DefaultDiscordPostDelay,
		CronSchedule:       DefaultCronSchedule,
		CronTimezone:       time.UTC,
		RunOnStartup:       true,
		MetricsListenAddr:  DefaultMetricsListenAddr,
		HTTPTimeout:        DefaultHTTPTimeout,
		OGMaxBodyBytes:     DefaultOGMaxBodyBytes,
		UserAgent:          DefaultUserAgent,
		LogLevel:           slog.LevelInfo,
		LogFormat:          "text",
	}

	if v := getTrimmed(lookup, "DRY_RUN"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("DRY_RUN: expected boolean, got %q", v))
		} else {
			cfg.DryRun = b
		}
	}

	rawMinifluxURL := getTrimmed(lookup, "MINIFLUX_BASE_URL")
	if rawMinifluxURL == "" {
		errs = append(errs, errors.New("MINIFLUX_BASE_URL is required"))
	} else if normalized, err := validateHTTPURL(rawMinifluxURL); err != nil {
		errs = append(errs, fmt.Errorf("MINIFLUX_BASE_URL: %w", err))
	} else {
		cfg.MinifluxBaseURL = normalized
	}

	apiToken, err := resolveSecret(lookup, "MINIFLUX_API_TOKEN")
	if err != nil {
		errs = append(errs, err)
	} else {
		cfg.MinifluxAPIToken = apiToken
	}

	cfg.MinifluxUsername = getTrimmed(lookup, "MINIFLUX_USERNAME")
	minifluxPass, err := resolveSecret(lookup, "MINIFLUX_PASSWORD")
	if err != nil {
		errs = append(errs, err)
	} else {
		cfg.MinifluxPassword = minifluxPass
	}

	if cfg.MinifluxAPIToken == "" && (cfg.MinifluxUsername == "" || cfg.MinifluxPassword == "") {
		errs = append(errs, errors.New("MINIFLUX_API_TOKEN (or MINIFLUX_USERNAME and MINIFLUX_PASSWORD) is required"))
	}

	if v := getTrimmed(lookup, "MINIFLUX_CATEGORY_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			errs = append(errs, fmt.Errorf("MINIFLUX_CATEGORY_ID: expected positive integer, got %q", v))
		} else {
			cfg.MinifluxCategoryID = id
		}
	}

	if v := getTrimmed(lookup, "MINIFLUX_FEED_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			errs = append(errs, fmt.Errorf("MINIFLUX_FEED_ID: expected positive integer, got %q", v))
		} else {
			cfg.MinifluxFeedID = id
		}
	}

	if v := getTrimmed(lookup, "MINIFLUX_BATCH_LIMIT"); v != "" {
		limit, err := strconv.Atoi(v)
		if err != nil || limit < 1 || limit > 500 {
			errs = append(errs, fmt.Errorf("MINIFLUX_BATCH_LIMIT: expected integer between 1 and 500, got %q", v))
		} else {
			cfg.MinifluxBatchLimit = limit
		}
	}

	if v := getTrimmed(lookup, "MINIFLUX_MARK_AS_READ"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("MINIFLUX_MARK_AS_READ: expected boolean, got %q", v))
		} else {
			cfg.MinifluxMarkAsRead = b
		}
	}

	discordToken, err := resolveSecret(lookup, "DISCORD_BOT_TOKEN")
	if err != nil {
		errs = append(errs, err)
	} else {
		cfg.DiscordBotToken = discordToken
	}

	cfg.DiscordChannelID = getTrimmed(lookup, "DISCORD_CHANNEL_ID")
	if !cfg.DryRun {
		if cfg.DiscordBotToken == "" {
			errs = append(errs, errors.New("DISCORD_BOT_TOKEN (or DISCORD_BOT_TOKEN_FILE) is required"))
		}
		if cfg.DiscordChannelID == "" {
			errs = append(errs, errors.New("DISCORD_CHANNEL_ID is required"))
		}
	}
	if cfg.DiscordChannelID != "" && !isDigits(cfg.DiscordChannelID) {
		errs = append(errs, fmt.Errorf("DISCORD_CHANNEL_ID: expected numeric Discord channel snowflake ID, got %q", cfg.DiscordChannelID))
	}

	if v := getTrimmed(lookup, "DISCORD_API_BASE_URL"); v != "" {
		normalized, err := validateHTTPURL(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("DISCORD_API_BASE_URL: %w", err))
		} else {
			cfg.DiscordAPIBaseURL = normalized
		}
	}

	if v := getTrimmed(lookup, "DISCORD_POST_DELAY"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("DISCORD_POST_DELAY: expected non-negative duration, got %q", v))
		} else {
			cfg.DiscordPostDelay = d
		}
	}

	if v := getTrimmed(lookup, "CRON_SCHEDULE"); v != "" {
		cfg.CronSchedule = v
	}
	if _, err := CronParser.Parse(cfg.CronSchedule); err != nil {
		errs = append(errs, fmt.Errorf("CRON_SCHEDULE %q: %w", cfg.CronSchedule, err))
	}

	tzName := DefaultCronTimezone
	if v := getTrimmed(lookup, "CRON_TIMEZONE"); v != "" {
		tzName = v
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		errs = append(errs, fmt.Errorf("CRON_TIMEZONE %q: %w", tzName, err))
	} else {
		cfg.CronTimezone = loc
	}

	if v := getTrimmed(lookup, "RUN_ON_STARTUP"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RUN_ON_STARTUP: expected boolean, got %q", v))
		} else {
			cfg.RunOnStartup = b
		}
	}

	if v := getTrimmed(lookup, "RUN_ONCE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RUN_ONCE: expected boolean, got %q", v))
		} else {
			cfg.RunOnce = b
		}
	}

	if v, ok := lookup("METRICS_LISTEN_ADDR"); ok {
		cfg.MetricsListenAddr = strings.TrimSpace(v)
	}

	if v := getTrimmed(lookup, "HTTP_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("HTTP_TIMEOUT: expected positive duration, got %q", v))
		} else {
			cfg.HTTPTimeout = d
		}
	}

	if v := getTrimmed(lookup, "OG_MAX_BODY_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1024 || n > 32*1024*1024 {
			errs = append(errs, fmt.Errorf("OG_MAX_BODY_BYTES: expected integer between 1024 and 33554432, got %q", v))
		} else {
			cfg.OGMaxBodyBytes = n
		}
	}

	if v := getTrimmed(lookup, "OG_ALLOW_PRIVATE_NETWORKS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("OG_ALLOW_PRIVATE_NETWORKS: expected boolean, got %q", v))
		} else {
			cfg.OGAllowPrivateNetworks = b
		}
	}

	if v := getTrimmed(lookup, "USER_AGENT"); v != "" {
		cfg.UserAgent = v
	}

	if v := getTrimmed(lookup, "LOG_LEVEL"); v != "" {
		lvl, err := parseLogLevel(v)
		if err != nil {
			errs = append(errs, err)
		} else {
			cfg.LogLevel = lvl
		}
	}

	if v := getTrimmed(lookup, "LOG_FORMAT"); v != "" {
		switch strings.ToLower(v) {
		case "text", "json":
			cfg.LogFormat = strings.ToLower(v)
		default:
			errs = append(errs, fmt.Errorf("LOG_FORMAT: expected \"text\" or \"json\", got %q", v))
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// LogAttrs returns sanitized configuration attributes suitable for startup debug logs.
func (c Config) LogAttrs() []any {
	authMode := "api_token"
	if c.MinifluxAPIToken == "" {
		authMode = "basic"
	}
	tz := "UTC"
	if c.CronTimezone != nil {
		tz = c.CronTimezone.String()
	}
	return []any{
		slog.String("miniflux_base_url", c.MinifluxBaseURL),
		slog.String("miniflux_auth_mode", authMode),
		slog.Int64("miniflux_category_id", c.MinifluxCategoryID),
		slog.Int64("miniflux_feed_id", c.MinifluxFeedID),
		slog.Int("miniflux_batch_limit", c.MinifluxBatchLimit),
		slog.Bool("miniflux_mark_as_read", c.MinifluxMarkAsRead),
		slog.String("discord_channel_id", c.DiscordChannelID),
		slog.String("discord_api_base_url", c.DiscordAPIBaseURL),
		slog.String("cron_schedule", c.CronSchedule),
		slog.String("cron_timezone", tz),
		slog.Bool("run_on_startup", c.RunOnStartup),
		slog.Bool("run_once", c.RunOnce),
		slog.Bool("dry_run", c.DryRun),
		slog.String("metrics_listen_addr", c.MetricsListenAddr),
		slog.Duration("http_timeout", c.HTTPTimeout),
		slog.Int64("og_max_body_bytes", c.OGMaxBodyBytes),
		slog.Bool("og_allow_private_networks", c.OGAllowPrivateNetworks),
	}
}

func getTrimmed(lookup LookupFunc, key string) string {
	v, ok := lookup(key)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func resolveSecret(lookup LookupFunc, key string) (string, error) {
	direct := getTrimmed(lookup, key)
	fileKey := key + "_FILE"
	filePath := getTrimmed(lookup, fileKey)

	if direct != "" && filePath != "" {
		return "", fmt.Errorf("cannot set both %s and %s", key, fileKey)
	}
	if filePath != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", fileKey, err)
		}
		val := strings.TrimSpace(string(raw))
		if val == "" {
			return "", fmt.Errorf("%s points to an empty secret file", fileKey)
		}
		return val, nil
	}
	return direct, nil
}

func validateHTTPURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q (expected http or https)", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("missing URL host")
	}
	if u.User != nil {
		return "", errors.New("embedded URL credentials are not allowed")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("LOG_LEVEL: expected debug, info, warn, or error, got %q", raw)
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
