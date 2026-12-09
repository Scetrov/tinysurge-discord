package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/Scetrov/tinysurge-discord/internal/bot"
	"github.com/Scetrov/tinysurge-discord/internal/config"
	"github.com/Scetrov/tinysurge-discord/internal/discord"
	"github.com/Scetrov/tinysurge-discord/internal/logging"
	"github.com/Scetrov/tinysurge-discord/internal/metrics"
	"github.com/Scetrov/tinysurge-discord/internal/miniflux"
	"github.com/Scetrov/tinysurge-discord/internal/opengraph"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr))
}

func run(args []string, lookup config.LookupFunc, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tinysurge-discord", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "Print version and exit")
	runHealthcheck := fs.Bool("healthcheck", false, "Probe the local metrics/healthz endpoint and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showVersion {
		_, _ = fmt.Fprintf(stdout, "tinysurge-discord %s\n", version)
		return 0
	}

	if *runHealthcheck {
		if err := probeLocalHealth(lookup); err != nil {
			_, _ = fmt.Fprintf(stderr, "healthcheck failed: %v\n", err)
			return 1
		}
		return 0
	}

	cfg, err := config.Load(lookup)
	if err != nil {
		bootLogger := logging.New(stdout, stderr, slog.LevelInfo, "text")
		bootLogger.Error("invalid configuration", slog.String("error", err.Error()))
		return 2
	}

	logger := logging.New(stdout, stderr, cfg.LogLevel, cfg.LogFormat)
	logger.Info("starting tinysurge-discord", slog.String("version", version))
	logger.Debug("loaded runtime configuration", cfg.LogAttrs()...)

	reg := metrics.New(version)
	ready := &atomic.Bool{}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var metricsServer *http.Server
	var serverErrCh chan error
	if cfg.MetricsListenAddr != "" {
		ln, listenErr := net.Listen("tcp", cfg.MetricsListenAddr)
		if listenErr != nil {
			logger.Error("failed to bind Prometheus metrics listener",
				slog.String("addr", cfg.MetricsListenAddr),
				slog.String("error", listenErr.Error()),
			)
			return 1
		}
		metricsServer = reg.NewServer(ln.Addr().String(), ready)
		serverErrCh = make(chan error, 1)
		logger.Info("Prometheus metrics and health server listening",
			slog.String("addr", ln.Addr().String()),
		)
		go func() {
			if serveErr := metricsServer.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				serverErrCh <- serveErr
			}
			close(serverErrCh)
		}()
	}

	httpClient := &http.Client{Timeout: cfg.HTTPTimeout}

	mfClient, err := miniflux.NewClient(miniflux.ClientConfig{
		BaseURL:    cfg.MinifluxBaseURL,
		APIToken:   cfg.MinifluxAPIToken,
		Username:   cfg.MinifluxUsername,
		Password:   cfg.MinifluxPassword,
		UserAgent:  cfg.UserAgent,
		HTTPClient: httpClient,
	})
	if err != nil {
		logger.Error("failed to initialize Miniflux client", slog.String("error", err.Error()))
		shutdownMetricsServer(metricsServer, logger)
		return 1
	}

	ogScraper := opengraph.NewScraper(opengraph.ScraperConfig{
		Timeout:              cfg.HTTPTimeout,
		MaxBodyBytes:         cfg.OGMaxBodyBytes,
		AllowPrivateNetworks: cfg.OGAllowPrivateNetworks,
		UserAgent:            cfg.UserAgent,
	})

	var discordClient bot.MessagePoster
	if !cfg.DryRun {
		dc, dcErr := discord.NewClient(discord.ClientConfig{
			BaseURL:    cfg.DiscordAPIBaseURL,
			BotToken:   cfg.DiscordBotToken,
			ChannelID:  cfg.DiscordChannelID,
			Version:    version,
			HTTPClient: httpClient,
			OnRateLimit: func() {
				reg.DiscordMessagesTotal.WithLabelValues("rate_limited").Inc()
			},
		})
		if dcErr != nil {
			logger.Error("failed to initialize Discord client", slog.String("error", dcErr.Error()))
			shutdownMetricsServer(metricsServer, logger)
			return 1
		}
		discordClient = dc
	}

	runner, err := bot.NewRunner(bot.RunnerDependencies{
		Config:   cfg,
		Miniflux: mfClient,
		Scraper:  ogScraper,
		Discord:  discordClient,
		Metrics:  reg,
		Logger:   logger,
		Ready:    ready,
	})
	if err != nil {
		logger.Error("failed to initialize bot runner", slog.String("error", err.Error()))
		shutdownMetricsServer(metricsServer, logger)
		return 1
	}

	runDone := make(chan error, 1)
	go func() {
		runDone <- runner.Run(ctx)
	}()

	var exitCode int
	select {
	case runErr := <-runDone:
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			logger.Error("bot stopped with error", slog.String("error", runErr.Error()))
			exitCode = 1
		}
	case srvErr := <-serverErrCh:
		if srvErr != nil {
			logger.Error("metrics HTTP server failed", slog.String("error", srvErr.Error()))
			stop()
			<-runDone
			exitCode = 1
		}
	}

	ready.Store(false)
	shutdownMetricsServer(metricsServer, logger)
	logger.Info("tinysurge-discord exited cleanly")
	return exitCode
}

func shutdownMetricsServer(srv *http.Server, logger *slog.Logger) {
	if srv == nil {
		return
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown of metrics HTTP server failed", slog.String("error", err.Error()))
	}
}

func probeLocalHealth(lookup config.LookupFunc) error {
	addr := config.DefaultMetricsListenAddr
	if lookup != nil {
		if v, ok := lookup("METRICS_LISTEN_ADDR"); ok && strings.TrimSpace(v) != "" {
			addr = strings.TrimSpace(v)
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid METRICS_LISTEN_ADDR %q: %w", addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	target := "http://" + net.JoinHostPort(host, port) + "/healthz"

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status %d from %s", resp.StatusCode, target)
	}
	return nil
}
