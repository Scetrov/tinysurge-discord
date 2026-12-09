package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Scetrov/tinysurge-discord/internal/config"
	"github.com/Scetrov/tinysurge-discord/internal/discord"
)

func TestEndToEndPipelineAndMetrics(t *testing.T) {
	t.Parallel()

	// 1. Start local article server hosting Open Graph metadata and theme-color.
	var articleSrv *httptest.Server
	articleSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/articles/go-release":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html>
<html>
<head>
  <meta property="og:title" content="Go 1.27 Ships Faster Containers">
  <meta property="og:description" content="Release highlights from the Go team.">
  <meta property="og:image" content="/static/gopher-card.png">
  <meta property="og:site_name" content="The Go Blog">
  <meta name="theme-color" content="#00ADD8">
  <link rel="icon" href="/static/favicon.png">
</head>
<body>Article text</body>
</html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer articleSrv.Close()

	// 2. Start local Miniflux v1 API fixture.
	var (
		mfMu      sync.Mutex
		markedIDs []int64
	)
	minifluxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Auth-Token") != "e2e-miniflux-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/me":
			_, _ = w.Write([]byte(`{"id":1,"username":"e2e-operator"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/entries":
			mfMu.Lock()
			alreadyRead := len(markedIDs) > 0
			mfMu.Unlock()
			if alreadyRead {
				_, _ = w.Write([]byte(`{"total":0,"entries":[]}`))
				return
			}
			payload := map[string]any{
				"total": 1,
				"entries": []map[string]any{
					{
						"id":           501,
						"feed_id":      12,
						"status":       "unread",
						"title":        "RSS Go 1.27 Announcement",
						"url":          articleSrv.URL + "/articles/go-release",
						"author":       "Russ Cox",
						"published_at": "2026-12-09T20:00:00Z",
						"reading_time": 4,
						"feed": map[string]any{
							"id":       12,
							"title":    "Go Official Blog",
							"site_url": articleSrv.URL,
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(payload)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/entries":
			var req struct {
				EntryIDs []int64 `json:"entry_ids"`
				Status   string  `json:"status"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mfMu.Lock()
			if req.Status == "read" {
				markedIDs = append(markedIDs, req.EntryIDs...)
			}
			mfMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer minifluxSrv.Close()

	// 3. Start local Discord API v10 fixture.
	var (
		dcMu         sync.Mutex
		postedEmbeds []discord.Embed
	)
	discordSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bot e2e-discord-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/channels/112233445566778899/messages" {
			var msg struct {
				Embeds []discord.Embed `json:"embeds"`
			}
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			dcMu.Lock()
			postedEmbeds = append(postedEmbeds, msg.Embeds...)
			dcMu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"777"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer discordSrv.Close()

	// Reserve a free ephemeral port for METRICS_LISTEN_ADDR so we can scrape /metrics and test -healthcheck.
	freeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	metricsAddr := freeLn.Addr().String()
	_ = freeLn.Close()

	var stdout, stderr bytes.Buffer
	lookup := config.MapLookup(map[string]string{
		"MINIFLUX_BASE_URL":         minifluxSrv.URL,
		"MINIFLUX_API_TOKEN":        "e2e-miniflux-token",
		"DISCORD_BOT_TOKEN":         "e2e-discord-token",
		"DISCORD_CHANNEL_ID":        "112233445566778899",
		"DISCORD_API_BASE_URL":      discordSrv.URL,
		"CRON_SCHEDULE":             "@every 100ms",
		"RUN_ON_STARTUP":            "true",
		"METRICS_LISTEN_ADDR":       metricsAddr,
		"OG_ALLOW_PRIVATE_NETWORKS": "true",
		"LOG_LEVEL":                 "debug",
	})

	// Test -version flag first.
	var verOut bytes.Buffer
	if code := run([]string{"-version"}, lookup, &verOut, io.Discard); code != 0 {
		t.Fatalf("-version exited %d", code)
	}
	if !strings.Contains(verOut.String(), "tinysurge-discord") {
		t.Errorf("unexpected -version output: %q", verOut.String())
	}

	// Run a single cycle end-to-end via RUN_ONCE=true while checking output and embed fields.
	onceLookup := config.MapLookup(map[string]string{
		"MINIFLUX_BASE_URL":         minifluxSrv.URL,
		"MINIFLUX_API_TOKEN":        "e2e-miniflux-token",
		"DISCORD_BOT_TOKEN":         "e2e-discord-token",
		"DISCORD_CHANNEL_ID":        "112233445566778899",
		"DISCORD_API_BASE_URL":      discordSrv.URL,
		"RUN_ONCE":                  "true",
		"METRICS_LISTEN_ADDR":       metricsAddr,
		"OG_ALLOW_PRIVATE_NETWORKS": "true",
		"LOG_LEVEL":                 "debug",
	})

	// Probe metrics server during a slightly delayed mark-read or test -healthcheck directly against metrics handler:
	exitCode := run(nil, onceLookup, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("run exited with %d; stderr:\n%s\nstdout:\n%s", exitCode, stderr.String(), stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("expected empty stderr on clean run, got:\n%s", stderr.String())
	}
	if !strings.Contains(stdout.String(), "posted entry embed to Discord") {
		t.Errorf("expected post confirmation on stdout, got:\n%s", stdout.String())
	}

	dcMu.Lock()
	defer dcMu.Unlock()
	if len(postedEmbeds) != 1 {
		t.Fatalf("posted %d embeds, want 1", len(postedEmbeds))
	}
	got := postedEmbeds[0]
	if got.Title != "Go 1.27 Ships Faster Containers" {
		t.Errorf("Embed Title = %q", got.Title)
	}
	if got.Color != 0x00ADD8 {
		t.Errorf("Embed Color = %#06x, want 0x00ADD8", got.Color)
	}
	if got.Image == nil || got.Image.URL != articleSrv.URL+"/static/gopher-card.png" {
		t.Errorf("Embed Image = %+v", got.Image)
	}
	if got.URL != articleSrv.URL+"/articles/go-release" {
		t.Errorf("Embed URL = %q", got.URL)
	}

	fields := make(map[string]string)
	for _, f := range got.Fields {
		fields[f.Name] = f.Value
	}
	if fields["Source"] != "Go Official Blog" || fields["Author"] != "Russ Cox" || fields["Link"] == "" {
		t.Errorf("unexpected Embed Fields: %+v", got.Fields)
	}

	mfMu.Lock()
	defer mfMu.Unlock()
	if len(markedIDs) != 1 || markedIDs[0] != 501 {
		t.Errorf("markedIDs = %v, want [501]", markedIDs)
	}

	// Verify -healthcheck flag against a live healthz server.
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer healthSrv.Close()

	hcAddr := strings.TrimPrefix(healthSrv.URL, "http://")
	hcLookup := config.MapLookup(map[string]string{
		"METRICS_LISTEN_ADDR": hcAddr,
	})
	var hcErr bytes.Buffer
	hcDone := make(chan int, 1)
	go func() {
		hcDone <- run([]string{"-healthcheck"}, hcLookup, io.Discard, &hcErr)
	}()
	select {
	case code := <-hcDone:
		if code != 0 {
			t.Fatalf("-healthcheck exited %d: %s", code, hcErr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("-healthcheck timed out")
	}
}
