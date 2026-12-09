package bot

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/Scetrov/tinysurge-discord/internal/config"
	"github.com/Scetrov/tinysurge-discord/internal/discord"
	"github.com/Scetrov/tinysurge-discord/internal/logging"
	"github.com/Scetrov/tinysurge-discord/internal/metrics"
	"github.com/Scetrov/tinysurge-discord/internal/miniflux"
	"github.com/Scetrov/tinysurge-discord/internal/opengraph"
)

type stubMiniflux struct {
	user       string
	userErr    error
	entries    []miniflux.Entry
	entriesErr error
	marked     []int64
	markErr    error
}

func (s *stubMiniflux) CurrentUser(_ context.Context) (string, error) {
	return s.user, s.userErr
}

func (s *stubMiniflux) UnreadEntries(_ context.Context, _ miniflux.EntriesFilter) ([]miniflux.Entry, error) {
	return s.entries, s.entriesErr
}

func (s *stubMiniflux) MarkEntriesRead(_ context.Context, ids []int64) error {
	if s.markErr != nil {
		return s.markErr
	}
	s.marked = append(s.marked, ids...)
	return nil
}

type stubScraper struct {
	byURL map[string]opengraph.Metadata
	err   error
}

func (s *stubScraper) Fetch(_ context.Context, targetURL string) (opengraph.Metadata, error) {
	if s.err != nil {
		return opengraph.Metadata{}, s.err
	}
	return s.byURL[targetURL], nil
}

type stubDiscord struct {
	posted  []discord.Embed
	failFor map[string]error
}

func (s *stubDiscord) PostEmbed(_ context.Context, e discord.Embed) error {
	if err, ok := s.failFor[e.URL]; ok {
		return err
	}
	s.posted = append(s.posted, e)
	return nil
}

func TestRunnerPartialFailureMarksOnlyPostedEntriesAsRead(t *testing.T) {
	t.Parallel()

	color := 0x22C55E
	mf := &stubMiniflux{
		user: "reader",
		entries: []miniflux.Entry{
			{ID: 1, Title: "First", URL: "https://a.example/1", Feed: miniflux.Feed{Title: "Feed A"}},
			{ID: 2, Title: "Second", URL: "https://a.example/2", Feed: miniflux.Feed{Title: "Feed A"}},
			{ID: 3, Title: "Third", URL: "https://a.example/3", Feed: miniflux.Feed{Title: "Feed A"}},
		},
	}
	scraper := &stubScraper{
		byURL: map[string]opengraph.Metadata{
			"https://a.example/1": {Title: "OG First", Color: &color},
			"https://a.example/3": {Title: "OG Third", Color: &color},
		},
	}
	dc := &stubDiscord{
		failFor: map[string]error{
			"https://a.example/2": errors.New("discord temporary failure"),
		},
	}

	var stdout, stderr bytes.Buffer
	runner, err := NewRunner(RunnerDependencies{
		Config: config.Config{
			MinifluxBatchLimit: 50,
			MinifluxMarkAsRead: true,
		},
		Miniflux: mf,
		Scraper:  scraper,
		Discord:  dc,
		Metrics:  metrics.New("test"),
		Logger:   logging.New(&stdout, &stderr, slog.LevelDebug, "text"),
	})
	if err != nil {
		t.Fatal(err)
	}

	pollErr := runner.PollOnce(context.Background())
	if pollErr == nil {
		t.Fatal("expected partial poll error when entry 2 failed")
	}

	if len(dc.posted) != 2 {
		t.Fatalf("posted %d embeds, want 2", len(dc.posted))
	}
	if !reflect.DeepEqual(mf.marked, []int64{1, 3}) {
		t.Fatalf("marked entries = %v, want [1 3] (entry 2 must stay unread)", mf.marked)
	}
}

func TestRunnerOpenGraphFailureStillPostsRSSFallback(t *testing.T) {
	t.Parallel()

	mf := &stubMiniflux{
		user: "reader",
		entries: []miniflux.Entry{
			{
				ID:     10,
				Title:  "RSS Headline Survives 403",
				URL:    "https://paywall.example/story",
				Author: "Reporter",
				Feed:   miniflux.Feed{Title: "Daily Wire"},
			},
		},
	}
	scraper := &stubScraper{err: errors.New("opengraph HTTP 403")}
	dc := &stubDiscord{}

	var stdout, stderr bytes.Buffer
	runner, err := NewRunner(RunnerDependencies{
		Config: config.Config{
			MinifluxBatchLimit: 10,
			MinifluxMarkAsRead: true,
			RunOnce:            true,
		},
		Miniflux: mf,
		Scraper:  scraper,
		Discord:  dc,
		Metrics:  metrics.New("test"),
		Logger:   logging.New(&stdout, &stderr, slog.LevelInfo, "text"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := runner.Run(context.Background()); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(dc.posted) != 1 || dc.posted[0].Title != "RSS Headline Survives 403" {
		t.Fatalf("expected RSS fallback embed to be posted, got: %+v", dc.posted)
	}
	if !reflect.DeepEqual(mf.marked, []int64{10}) {
		t.Errorf("marked = %v, want [10]", mf.marked)
	}
}

func TestRunnerDryRunDoesNotPostOrMarkRead(t *testing.T) {
	t.Parallel()

	mf := &stubMiniflux{
		user: "reader",
		entries: []miniflux.Entry{
			{ID: 99, Title: "Dry Run Item", URL: "https://example.org/99"},
		},
	}
	scraper := &stubScraper{}

	runner, err := NewRunner(RunnerDependencies{
		Config: config.Config{
			MinifluxBatchLimit: 10,
			MinifluxMarkAsRead: true,
			DryRun:             true,
			RunOnce:            true,
		},
		Miniflux: mf,
		Scraper:  scraper,
		Metrics:  metrics.New("test"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := runner.Run(context.Background()); err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if len(mf.marked) != 0 {
		t.Errorf("DryRun should not mark entries read, got %v", mf.marked)
	}
}

func TestRunnerCronScheduleAndInMemoryDeduplication(t *testing.T) {
	t.Parallel()

	mf := &stubMiniflux{
		user: "reader",
		entries: []miniflux.Entry{
			{ID: 404, Title: "Scheduled Item", URL: "https://example.org/404"},
		},
	}
	dc := &stubDiscord{}

	runner, err := NewRunner(RunnerDependencies{
		Config: config.Config{
			MinifluxBatchLimit: 10,
			MinifluxMarkAsRead: false, // keep unread in Miniflux; rely on in-memory seen cache
			CronSchedule:       "@every 80ms",
			RunOnStartup:       true,
		},
		Miniflux: mf,
		Scraper:  &stubScraper{},
		Discord:  dc,
		Metrics:  metrics.New("test"),
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx)
	}()

	// Let startup poll + at least one scheduled tick run, then cancel.
	_ = sleepContext(context.Background(), 180_000_000) // 180ms
	cancel()

	if runErr := <-done; runErr != nil {
		t.Fatalf("cron Run returned error: %v", runErr)
	}
	if len(dc.posted) != 1 {
		t.Fatalf("expected item 404 to be posted exactly once across ticks, got %d", len(dc.posted))
	}
}

