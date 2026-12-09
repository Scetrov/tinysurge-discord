package miniflux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Category represents a Miniflux feed category.
type Category struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// Feed represents the Miniflux feed metadata embedded in an entry.
type Feed struct {
	ID       int64     `json:"id"`
	Title    string    `json:"title"`
	SiteURL  string    `json:"site_url"`
	FeedURL  string    `json:"feed_url"`
	IconURL  string    `json:"-"`
	Category *Category `json:"category,omitempty"`
}

// Enclosure represents a media attachment on an RSS/Atom entry.
type Enclosure struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

// Entry represents a single RSS/Atom entry returned by Miniflux.
type Entry struct {
	ID          int64       `json:"id"`
	FeedID      int64       `json:"feed_id"`
	Status      string      `json:"status"`
	Title       string      `json:"title"`
	URL         string      `json:"url"`
	CommentsURL string      `json:"comments_url"`
	PublishedAt time.Time   `json:"published_at"`
	CreatedAt   time.Time   `json:"created_at"`
	Content     string      `json:"content"`
	Author      string      `json:"author"`
	ReadingTime int         `json:"reading_time"`
	Tags        []string    `json:"tags"`
	Enclosures  []Enclosure `json:"enclosures"`
	Feed        Feed        `json:"feed"`
}

// EntriesFilter controls which unread entries are fetched from Miniflux.
type EntriesFilter struct {
	Limit      int
	CategoryID int64
	FeedID     int64
}

type entriesResponse struct {
	Total   int     `json:"total"`
	Entries []Entry `json:"entries"`
}

type meResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type updateEntriesRequest struct {
	EntryIDs []int64 `json:"entry_ids"`
	Status   string  `json:"status"`
}

// ClientConfig configures a Miniflux v1 REST API client.
type ClientConfig struct {
	BaseURL    string
	APIToken   string
	Username   string
	Password   string
	UserAgent  string
	HTTPClient *http.Client
}

// Client interacts with the Miniflux v1 REST API.
type Client struct {
	baseURL    string
	apiToken   string
	username   string
	password   string
	userAgent  string
	httpClient *http.Client
}

// NewClient constructs a Miniflux API client.
func NewClient(cfg ClientConfig) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("miniflux: base URL is required")
	}
	if cfg.APIToken == "" && (cfg.Username == "" || cfg.Password == "") {
		return nil, errors.New("miniflux: API token or username/password is required")
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = "tinysurge-discord"
	}
	return &Client{
		baseURL:    base,
		apiToken:   cfg.APIToken,
		username:   cfg.Username,
		password:   cfg.Password,
		userAgent:  ua,
		httpClient: hc,
	}, nil
}

// CurrentUser verifies API connectivity and credentials via GET /v1/me.
func (c *Client) CurrentUser(ctx context.Context) (string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/me", nil)
	if err != nil {
		return "", err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("miniflux GET /v1/me: %w", sanitizeURLError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", readAPIError("GET /v1/me", resp)
	}

	var me meResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&me); err != nil {
		return "", fmt.Errorf("miniflux decode /v1/me: %w", err)
	}
	return me.Username, nil
}

// UnreadEntries fetches unread entries ordered oldest-first by published_at.
func (c *Client) UnreadEntries(ctx context.Context, filter EntriesFilter) ([]Entry, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}

	query := url.Values{}
	query.Set("status", "unread")
	query.Set("order", "published_at")
	query.Set("direction", "asc")
	query.Set("limit", strconv.Itoa(limit))

	endpoint := "/v1/entries"
	if filter.FeedID > 0 {
		endpoint = fmt.Sprintf("/v1/feeds/%d/entries", filter.FeedID)
	} else if filter.CategoryID > 0 {
		query.Set("category_id", strconv.FormatInt(filter.CategoryID, 10))
	}

	pathWithQuery := endpoint + "?" + query.Encode()
	req, err := c.newRequest(ctx, http.MethodGet, pathWithQuery, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("miniflux GET %s: %w", endpoint, sanitizeURLError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError("GET "+endpoint, resp)
	}

	var payload entriesResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024*1024)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("miniflux decode %s: %w", endpoint, err)
	}

	if filter.FeedID > 0 && filter.CategoryID > 0 {
		filtered := payload.Entries[:0]
		for _, entry := range payload.Entries {
			if entry.Feed.Category != nil && entry.Feed.Category.ID == filter.CategoryID {
				filtered = append(filtered, entry)
			}
		}
		return filtered, nil
	}

	return payload.Entries, nil
}

// MarkEntriesRead marks the given entry IDs as read via PUT /v1/entries.
func (c *Client) MarkEntriesRead(ctx context.Context, entryIDs []int64) error {
	if len(entryIDs) == 0 {
		return nil
	}

	bodyBytes, err := json.Marshal(updateEntriesRequest{
		EntryIDs: entryIDs,
		Status:   "read",
	})
	if err != nil {
		return fmt.Errorf("miniflux marshal status update: %w", err)
	}

	req, err := c.newRequest(ctx, http.MethodPut, "/v1/entries", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("miniflux PUT /v1/entries: %w", sanitizeURLError(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("miniflux PUT /v1/entries failed with HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("miniflux build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if c.apiToken != "" {
		req.Header.Set("X-Auth-Token", c.apiToken)
	} else {
		req.SetBasicAuth(c.username, c.password)
	}
	return req, nil
}

func readAPIError(op string, resp *http.Response) error {
	var apiErr struct {
		ErrorMessage string `json:"error_message"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if len(raw) > 0 && json.Unmarshal(raw, &apiErr) == nil && apiErr.ErrorMessage != "" {
		return fmt.Errorf("miniflux %s failed with HTTP %d: %s", op, resp.StatusCode, apiErr.ErrorMessage)
	}
	return fmt.Errorf("miniflux %s failed with HTTP %d", op, resp.StatusCode)
}

func sanitizeURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		if parsed, parseErr := url.Parse(uerr.URL); parseErr == nil && parsed.User != nil {
			parsed.User = nil
			uerr.URL = parsed.String()
		}
	}
	return err
}
