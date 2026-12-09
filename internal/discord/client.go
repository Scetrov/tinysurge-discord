package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://discord.com/api/v10"
	maxRetries     = 3
)

// EmbedAuthor represents the top brand/author bar of a Discord embed.
type EmbedAuthor struct {
	Name    string `json:"name"`
	URL     string `json:"url,omitempty"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedImage represents the hero image of a Discord embed.
type EmbedImage struct {
	URL string `json:"url"`
}

// EmbedFooter represents the bottom footer line of a Discord embed.
type EmbedFooter struct {
	Text    string `json:"text"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedField represents an inline or block metadata field in a Discord embed.
type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// Embed represents a Discord Rich Embed object (API v10).
type Embed struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	URL         string       `json:"url,omitempty"`
	Timestamp   string       `json:"timestamp,omitempty"`
	Color       int          `json:"color,omitempty"`
	Author      *EmbedAuthor `json:"author,omitempty"`
	Image       *EmbedImage  `json:"image,omitempty"`
	Footer      *EmbedFooter `json:"footer,omitempty"`
	Fields      []EmbedField `json:"fields,omitempty"`
}

type createMessageRequest struct {
	Embeds []Embed `json:"embeds"`
}

type rateLimitResponse struct {
	Message    string  `json:"message"`
	RetryAfter float64 `json:"retry_after"`
}

// ClientConfig configures a Discord REST v10 bot client.
type ClientConfig struct {
	BaseURL     string
	BotToken    string
	ChannelID   string
	Version     string
	HTTPClient  *http.Client
	OnRateLimit func()
}

// Client posts messages and embeds to a Discord channel using a Bot token.
type Client struct {
	baseURL     string
	botToken    string
	channelID   string
	userAgent   string
	httpClient  *http.Client
	onRateLimit func()
}

// NewClient constructs a Discord REST v10 client.
func NewClient(cfg ClientConfig) (*Client, error) {
	token := strings.TrimSpace(cfg.BotToken)
	if token == "" {
		return nil, errors.New("discord: bot token is required")
	}
	channelID := strings.TrimSpace(cfg.ChannelID)
	if channelID == "" {
		return nil, errors.New("discord: channel ID is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	ver := strings.TrimSpace(cfg.Version)
	if ver == "" {
		ver = "0.1.0"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}

	return &Client{
		baseURL:     base,
		botToken:    token,
		channelID:   channelID,
		userAgent:   fmt.Sprintf("DiscordBot (https://github.com/Scetrov/tinysurge-discord, %s)", ver),
		httpClient:  hc,
		onRateLimit: cfg.OnRateLimit,
	}, nil
}

// PostEmbed sends a single rich embed message to the configured Discord channel,
// respecting HTTP 429 rate-limit responses and transient 5xx retries.
func (c *Client) PostEmbed(ctx context.Context, embed Embed) error {
	payload, err := json.Marshal(createMessageRequest{
		Embeds: []Embed{embed},
	})
	if err != nil {
		return fmt.Errorf("discord marshal message: %w", err)
	}

	endpoint := fmt.Sprintf("%s/channels/%s/messages", c.baseURL, c.channelID)

	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("discord create request: %w", err)
		}
		req.Header.Set("Authorization", "Bot "+c.botToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("discord POST message: %w", err)
		}

		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			if c.onRateLimit != nil {
				c.onRateLimit()
			}
			if attempt == maxRetries {
				return errors.New("discord rate limit exceeded after maximum retries")
			}
			wait := parseRetryAfter(resp.Header, body)
			if err := sleepWithContext(ctx, wait); err != nil {
				return err
			}
			continue
		}

		if resp.StatusCode >= 500 && attempt < maxRetries {
			backoff := time.Duration(attempt+1) * 500 * time.Millisecond
			if err := sleepWithContext(ctx, backoff); err != nil {
				return err
			}
			continue
		}

		return formatDiscordAPIError(resp.StatusCode, body)
	}

	return errors.New("discord POST message exhausted retries")
}

func parseRetryAfter(h http.Header, body []byte) time.Duration {
	var rl rateLimitResponse
	if len(body) > 0 && json.Unmarshal(body, &rl) == nil && rl.RetryAfter > 0 && !math.IsNaN(rl.RetryAfter) {
		d := time.Duration(math.Ceil(rl.RetryAfter*1000)) * time.Millisecond
		return clampRetryDelay(d)
	}
	for _, key := range []string{"Retry-After", "X-RateLimit-Reset-After"} {
		if raw := strings.TrimSpace(h.Get(key)); raw != "" {
			if secs, err := strconv.ParseFloat(raw, 64); err == nil && secs > 0 && !math.IsNaN(secs) {
				d := time.Duration(math.Ceil(secs*1000)) * time.Millisecond
				return clampRetryDelay(d)
			}
		}
	}
	return time.Second
}

func clampRetryDelay(d time.Duration) time.Duration {
	if d < 50*time.Millisecond {
		return 50 * time.Millisecond
	}
	if d > 60*time.Second {
		return 60 * time.Second
	}
	return d
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func formatDiscordAPIError(statusCode int, body []byte) error {
	var apiErr struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if len(body) > 0 && json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
		if apiErr.Code != 0 {
			return fmt.Errorf("discord API HTTP %d (code %d): %s", statusCode, apiErr.Code, apiErr.Message)
		}
		return fmt.Errorf("discord API HTTP %d: %s", statusCode, apiErr.Message)
	}
	return fmt.Errorf("discord API HTTP %d", statusCode)
}
