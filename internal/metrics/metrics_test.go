package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMetricsAndHealthEndpoints(t *testing.T) {
	t.Parallel()

	m := New("v1.2.3")
	m.RunsTotal.WithLabelValues("success").Inc()
	m.MinifluxEntriesFetched.Add(4)
	m.OpenGraphRequestsTotal.WithLabelValues("success", "meta").Inc()
	m.DiscordMessagesTotal.WithLabelValues("success").Inc()

	ready := &atomic.Bool{}
	srv := httptest.NewServer(m.Handler(ready))
	defer srv.Close()

	// /healthz returns 200 immediately.
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/healthz status = %d, want 200", resp.StatusCode)
	}

	// /readyz returns 503 before ready is set, then 200 once ready.
	resp, err = http.Get(srv.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("/readyz initial status = %d, want 503", resp.StatusCode)
	}

	ready.Store(true)
	resp, err = http.Get(srv.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/readyz ready status = %d, want 200", resp.StatusCode)
	}

	// /metrics exposes custom Prometheus counters and build info.
	resp, err = http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", resp.StatusCode)
	}

	text := string(body)
	for _, expected := range []string{
		`tinysurge_build_info{`,
		`version="v1.2.3"`,
		`tinysurge_runs_total{status="success"} 1`,
		`tinysurge_miniflux_entries_fetched_total 4`,
		`tinysurge_opengraph_requests_total{color_source="meta",status="success"} 1`,
		`tinysurge_discord_messages_total{status="success"} 1`,
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("metrics output missing %q:\n%s", expected, text)
		}
	}
}
