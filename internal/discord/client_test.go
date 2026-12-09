package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPostEmbedSuccessAndHeaders(t *testing.T) {
	t.Parallel()

	var gotPayload createMessageRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/channels/555666777/messages" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bot secret-bot-token" {
			t.Errorf("Authorization = %q", auth)
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "DiscordBot (https://github.com/Scetrov/tinysurge-discord, ") {
			t.Errorf("User-Agent = %q", ua)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"999"}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:   srv.URL,
		BotToken:  "secret-bot-token",
		ChannelID: "555666777",
		Version:   "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}

	err = client.PostEmbed(context.Background(), Embed{
		Title: "Test Embed",
		URL:   "https://example.com/article",
		Color: 0x5865F2,
	})
	if err != nil {
		t.Fatalf("PostEmbed failed: %v", err)
	}
	if len(gotPayload.Embeds) != 1 || gotPayload.Embeds[0].Title != "Test Embed" {
		t.Fatalf("unexpected sent embeds: %+v", gotPayload.Embeds)
	}
}

func TestPostEmbedHandlesRateLimitRetry(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	var rateLimitedCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"You are being rate limited.","retry_after":0.05}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"1000"}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:   srv.URL,
		BotToken:  "bot-token",
		ChannelID: "12345",
		OnRateLimit: func() {
			rateLimitedCalls.Add(1)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := client.PostEmbed(context.Background(), Embed{Title: "Retry Me"}); err != nil {
		t.Fatalf("expected retry after 429 to succeed, got: %v", err)
	}
	if attempts.Load() != 2 || rateLimitedCalls.Load() != 1 {
		t.Errorf("attempts=%d rateLimitedCalls=%d, want 2 and 1", attempts.Load(), rateLimitedCalls.Load())
	}
}

func TestPostEmbedReturnsFormattedAPIErrorWithoutTokenLeak(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":50013,"message":"Missing Permissions"}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:   srv.URL,
		BotToken:  "never-leak-this-token",
		ChannelID: "12345",
	})
	if err != nil {
		t.Fatal(err)
	}

	err = client.PostEmbed(context.Background(), Embed{Title: "Denied"})
	if err == nil {
		t.Fatal("expected error on 403")
	}
	if !strings.Contains(err.Error(), "Missing Permissions") || !strings.Contains(err.Error(), "50013") {
		t.Errorf("unexpected error text: %v", err)
	}
	if strings.Contains(err.Error(), "never-leak-this-token") {
		t.Fatal("bot token leaked in error string")
	}
}
