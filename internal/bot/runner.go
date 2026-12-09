package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Scetrov/tinysurge-discord/internal/config"
	"github.com/Scetrov/tinysurge-discord/internal/discord"
	"github.com/Scetrov/tinysurge-discord/internal/embed"
	"github.com/Scetrov/tinysurge-discord/internal/metrics"
	"github.com/Scetrov/tinysurge-discord/internal/miniflux"
	"github.com/Scetrov/tinysurge-discord/internal/opengraph"
	"github.com/robfig/cron/v3"
)

const maxSeenCacheSize = 4096

// FeedReader abstracts Miniflux operations for testability.
type FeedReader interface {
	CurrentUser(ctx context.Context) (string, error)
	UnreadEntries(ctx context.Context, filter miniflux.EntriesFilter) ([]miniflux.Entry, error)
	MarkEntriesRead(ctx context.Context, entryIDs []int64) error
}

// PageScraper abstracts fetching Open Graph metadata and colour hints from an article URL.
type PageScraper interface {
	Fetch(ctx context.Context, targetURL string) (opengraph.Metadata, error)
}

// MessagePoster abstracts posting a Rich Embed to Discord.
type MessagePoster interface {
	PostEmbed(ctx context.Context, embed discord.Embed) error
}

// RunnerDependencies wires external clients, observability, and state into a Runner.
type RunnerDependencies struct {
	Config   config.Config
	Miniflux FeedReader
	Scraper  PageScraper
	Discord  MessagePoster
	Metrics  *metrics.Metrics
	Logger   *slog.Logger
	Ready    *atomic.Bool
}

// Runner coordinates cron scheduling, Miniflux polling, OG scraping, and Discord posting.
type Runner struct {
	cfg      config.Config
	miniflux FeedReader
	scraper  PageScraper
	discord  MessagePoster
	metrics  *metrics.Metrics
	logger   *slog.Logger
	ready    *atomic.Bool

	running atomic.Bool

	seenMu    sync.Mutex
	seenOrder []int64
	seenSet   map[int64]struct{}
}

// NewRunner constructs a new Runner from validated configuration and dependencies.
func NewRunner(deps RunnerDependencies) (*Runner, error) {
	if deps.Miniflux == nil {
		return nil, errors.New("bot: Miniflux client is required")
	}
	if deps.Scraper == nil {
		return nil, errors.New("bot: OpenGraph scraper is required")
	}
	if !deps.Config.DryRun && deps.Discord == nil {
		return nil, errors.New("bot: Discord client is required when DRY_RUN is false")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	m := deps.Metrics
	if m == nil {
		m = metrics.New("dev")
	}
	return &Runner{
		cfg:      deps.Config,
		miniflux: deps.Miniflux,
		scraper:  deps.Scraper,
		discord:  deps.Discord,
		metrics:  m,
		logger:   logger,
		ready:    deps.Ready,
		seenSet:  make(map[int64]struct{}),
	}, nil
}

// Run verifies Miniflux authentication and executes either a single poll cycle
// (RUN_ONCE=true) or continuous cron-scheduled polling until ctx is cancelled.
func (r *Runner) Run(ctx context.Context) error {
	username, err := r.miniflux.CurrentUser(ctx)
	if err != nil {
		r.metrics.MinifluxRequestsTotal.WithLabelValues("me", "error").Inc()
		return fmt.Errorf("verify Miniflux connectivity: %w", err)
	}
	r.metrics.MinifluxRequestsTotal.WithLabelValues("me", "success").Inc()
	r.logger.Info("authenticated with Miniflux", slog.String("username", username))

	if r.ready != nil {
		r.ready.Store(true)
	}

	if r.cfg.RunOnce {
		r.logger.Info("running single poll cycle (RUN_ONCE=true)")
		return r.PollOnce(ctx)
	}

	loc := r.cfg.CronTimezone
	if loc == nil {
		loc = time.UTC
	}
	scheduler := cron.New(
		cron.WithParser(config.CronParser),
		cron.WithLocation(loc),
	)

	entryID, err := scheduler.AddFunc(r.cfg.CronSchedule, func() {
		if ctx.Err() != nil {
			return
		}
		if pollErr := r.PollOnce(ctx); pollErr != nil && !errors.Is(pollErr, context.Canceled) {
			r.logger.Error("scheduled poll cycle completed with errors", slog.String("error", pollErr.Error()))
		}
	})
	if err != nil {
		return fmt.Errorf("register cron schedule %q: %w", r.cfg.CronSchedule, err)
	}

	if r.cfg.RunOnStartup {
		r.logger.Info("executing initial startup poll cycle")
		if pollErr := r.PollOnce(ctx); pollErr != nil && !errors.Is(pollErr, context.Canceled) {
			r.logger.Error("startup poll cycle completed with errors", slog.String("error", pollErr.Error()))
		}
	}

	scheduler.Start()
	nextRun := scheduler.Entry(entryID).Next
	r.logger.Info("cron scheduler started",
		slog.String("schedule", r.cfg.CronSchedule),
		slog.String("timezone", loc.String()),
		slog.Time("next_run", nextRun),
	)

	<-ctx.Done()
	r.logger.Info("shutting down cron scheduler")
	stopCtx := scheduler.Stop()
	<-stopCtx.Done()
	return nil
}

// PollOnce performs a single Miniflux fetch -> OpenGraph scrape -> Discord post cycle.
func (r *Runner) PollOnce(ctx context.Context) error {
	if !r.running.CompareAndSwap(false, true) {
		r.logger.Warn("skipping scheduled poll cycle because a previous cycle is still running")
		r.metrics.RunsTotal.WithLabelValues("skipped_overlap").Inc()
		return nil
	}
	defer r.running.Store(false)

	start := time.Now()
	r.metrics.LastRunTimestamp.Set(float64(start.Unix()))
	defer func() {
		r.metrics.RunDurationSeconds.Observe(time.Since(start).Seconds())
	}()

	r.logger.Debug("polling Miniflux for unread entries",
		slog.Int("limit", r.cfg.MinifluxBatchLimit),
		slog.Int64("category_id", r.cfg.MinifluxCategoryID),
		slog.Int64("feed_id", r.cfg.MinifluxFeedID),
	)

	entries, err := r.miniflux.UnreadEntries(ctx, miniflux.EntriesFilter{
		Limit:      r.cfg.MinifluxBatchLimit,
		CategoryID: r.cfg.MinifluxCategoryID,
		FeedID:     r.cfg.MinifluxFeedID,
	})
	if err != nil {
		r.metrics.MinifluxRequestsTotal.WithLabelValues("get_unread", "error").Inc()
		r.metrics.RunsTotal.WithLabelValues("error").Inc()
		return fmt.Errorf("fetch unread Miniflux entries: %w", err)
	}
	r.metrics.MinifluxRequestsTotal.WithLabelValues("get_unread", "success").Inc()
	r.metrics.MinifluxEntriesFetched.Add(float64(len(entries)))

	if len(entries) == 0 {
		r.logger.Debug("no unread entries found in Miniflux")
		r.metrics.RunsTotal.WithLabelValues("success").Inc()
		r.metrics.LastSuccessTimestamp.Set(float64(time.Now().Unix()))
		return nil
	}

	r.logger.Info("fetched unread entries from Miniflux", slog.Int("count", len(entries)))

	var (
		postedCount int
		errList     []error
	)

	for idx, entry := range entries {
		if err := ctx.Err(); err != nil {
			errList = append(errList, err)
			break
		}
		if r.isSeen(entry.ID) {
			r.logger.Debug("skipping already-processed entry in memory cache", slog.Int64("entry_id", entry.ID))
			continue
		}

		ogMeta := r.scrapeMetadata(ctx, entry)
		builtEmbed := embed.Build(entry, ogMeta)

		if r.cfg.DryRun {
			hasImage := builtEmbed.Image != nil && builtEmbed.Image.URL != ""
			r.logger.Info("dry-run prepared Discord embed",
				slog.Int64("entry_id", entry.ID),
				slog.String("title", builtEmbed.Title),
				slog.String("url", builtEmbed.URL),
				slog.String("color_hex", fmt.Sprintf("#%06x", builtEmbed.Color)),
				slog.Bool("has_image", hasImage),
			)
			postedCount++
			continue
		}

		postStart := time.Now()
		postErr := r.discord.PostEmbed(ctx, builtEmbed)
		r.metrics.DiscordDurationSeconds.Observe(time.Since(postStart).Seconds())
		if postErr != nil {
			r.metrics.DiscordMessagesTotal.WithLabelValues("error").Inc()
			r.logger.Error("failed to post embed to Discord",
				slog.Int64("entry_id", entry.ID),
				slog.String("url", entry.URL),
				slog.String("error", postErr.Error()),
			)
			errList = append(errList, fmt.Errorf("entry %d: %w", entry.ID, postErr))
			continue
		}
		r.metrics.DiscordMessagesTotal.WithLabelValues("success").Inc()
		postedCount++

		r.logger.Info("posted entry embed to Discord",
			slog.Int64("entry_id", entry.ID),
			slog.String("title", builtEmbed.Title),
			slog.String("feed", entry.Feed.Title),
			slog.String("url", builtEmbed.URL),
			slog.String("color_hex", fmt.Sprintf("#%06x", builtEmbed.Color)),
		)

		r.rememberSeen(entry.ID)

		if r.cfg.MinifluxMarkAsRead {
			if markErr := r.miniflux.MarkEntriesRead(ctx, []int64{entry.ID}); markErr != nil {
				r.metrics.MinifluxRequestsTotal.WithLabelValues("mark_read", "error").Inc()
				r.logger.Error("failed to mark posted entry as read in Miniflux",
					slog.Int64("entry_id", entry.ID),
					slog.String("error", markErr.Error()),
				)
				errList = append(errList, fmt.Errorf("mark read entry %d: %w", entry.ID, markErr))
			} else {
				r.metrics.MinifluxRequestsTotal.WithLabelValues("mark_read", "success").Inc()
				r.logger.Debug("marked entry as read in Miniflux", slog.Int64("entry_id", entry.ID))
			}
		}

		if idx < len(entries)-1 && r.cfg.DiscordPostDelay > 0 {
			if sleepErr := sleepContext(ctx, r.cfg.DiscordPostDelay); sleepErr != nil {
				errList = append(errList, sleepErr)
				break
			}
		}
	}

	if len(errList) > 0 {
		status := "error"
		if postedCount > 0 {
			status = "partial_error"
		}
		r.metrics.RunsTotal.WithLabelValues(status).Inc()
		return errors.Join(errList...)
	}

	r.metrics.RunsTotal.WithLabelValues("success").Inc()
	r.metrics.LastSuccessTimestamp.Set(float64(time.Now().Unix()))
	return nil
}

func (r *Runner) scrapeMetadata(ctx context.Context, entry miniflux.Entry) opengraph.Metadata {
	if entry.URL == "" {
		r.metrics.OpenGraphRequestsTotal.WithLabelValues("fallback", "fallback").Inc()
		return opengraph.Metadata{}
	}

	start := time.Now()
	meta, err := r.scraper.Fetch(ctx, entry.URL)
	r.metrics.OpenGraphDurationSeconds.Observe(time.Since(start).Seconds())
	if err != nil {
		r.metrics.OpenGraphRequestsTotal.WithLabelValues("error", "fallback").Inc()
		r.logger.Warn("failed to fetch Open Graph metadata; falling back to RSS data",
			slog.Int64("entry_id", entry.ID),
			slog.String("url", entry.URL),
			slog.String("error", err.Error()),
		)
		return opengraph.Metadata{}
	}

	colorSource := "fallback"
	if meta.Color != nil {
		colorSource = "meta"
	}
	r.metrics.OpenGraphRequestsTotal.WithLabelValues("success", colorSource).Inc()
	r.logger.Debug("extracted Open Graph metadata",
		slog.Int64("entry_id", entry.ID),
		slog.String("url", entry.URL),
		slog.String("og_title", meta.Title),
		slog.String("og_image", meta.ImageURL),
		slog.String("color_hint", meta.ColorRaw),
	)
	return meta
}

func (r *Runner) isSeen(id int64) bool {
	r.seenMu.Lock()
	defer r.seenMu.Unlock()
	_, ok := r.seenSet[id]
	return ok
}

func (r *Runner) rememberSeen(id int64) {
	r.seenMu.Lock()
	defer r.seenMu.Unlock()
	if _, exists := r.seenSet[id]; exists {
		return
	}
	if len(r.seenOrder) >= maxSeenCacheSize {
		evict := r.seenOrder[0]
		r.seenOrder = r.seenOrder[1:]
		delete(r.seenSet, evict)
	}
	r.seenOrder = append(r.seenOrder, id)
	r.seenSet[id] = struct{}{}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
