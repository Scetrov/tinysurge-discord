package miniflux

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestClientTokenAuthUnreadAndMarkRead(t *testing.T) {
	t.Parallel()

	var markedIDs []int64
	var markedStatus string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Auth-Token"); got != "valid-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error_message":"Access Unauthorized"}`))
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/me":
			_, _ = w.Write([]byte(`{"id":1,"username":"operator"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/entries":
			q := r.URL.Query()
			if q.Get("status") != "unread" || q.Get("order") != "published_at" || q.Get("direction") != "asc" {
				t.Errorf("unexpected query params: %v", q)
			}
			if q.Get("category_id") != "9" || q.Get("limit") != "10" {
				t.Errorf("unexpected filter params: %v", q)
			}
			_, _ = w.Write([]byte(`{
				"total": 1,
				"entries": [{
					"id": 101,
					"feed_id": 5,
					"status": "unread",
					"title": "Hello World",
					"url": "https://blog.example.com/hello",
					"author": "Alice",
					"published_at": "2026-12-09T10:00:00Z",
					"reading_time": 3,
					"feed": {
						"id": 5,
						"title": "Example Blog",
						"site_url": "https://blog.example.com"
					}
				}]
			}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/entries":
			var body updateEntriesRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode PUT /v1/entries: %v", err)
			}
			markedIDs = body.EntryIDs
			markedStatus = body.Status
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:  srv.URL,
		APIToken: "valid-token",
	})
	if err != nil {
		t.Fatal(err)
	}

	user, err := client.CurrentUser(context.Background())
	if err != nil {
		t.Fatalf("CurrentUser failed: %v", err)
	}
	if user != "operator" {
		t.Errorf("CurrentUser = %q, want operator", user)
	}

	entries, err := client.UnreadEntries(context.Background(), EntriesFilter{
		Limit:      10,
		CategoryID: 9,
	})
	if err != nil {
		t.Fatalf("UnreadEntries failed: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != 101 || entries[0].Feed.Title != "Example Blog" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	if err := client.MarkEntriesRead(context.Background(), []int64{101}); err != nil {
		t.Fatalf("MarkEntriesRead failed: %v", err)
	}
	if !reflect.DeepEqual(markedIDs, []int64{101}) || markedStatus != "read" {
		t.Errorf("PUT /v1/entries got ids=%v status=%q", markedIDs, markedStatus)
	}
}

func TestClientBasicAuthFeedFilterAndUnauthorized(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "reader" || p != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error_message":"Bad credentials"}`))
			return
		}
		if r.URL.Path != "/v1/feeds/42/entries" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"total":0,"entries":[]}`))
	}))
	defer srv.Close()

	goodClient, err := NewClient(ClientConfig{
		BaseURL:  srv.URL,
		Username: "reader",
		Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := goodClient.UnreadEntries(context.Background(), EntriesFilter{FeedID: 42})
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected 0 entries without error, got %v, %v", entries, err)
	}

	badClient, err := NewClient(ClientConfig{
		BaseURL:  srv.URL,
		APIToken: "wrong",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = badClient.CurrentUser(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Bad credentials") {
		t.Fatalf("expected Bad credentials error, got %v", err)
	}
}
