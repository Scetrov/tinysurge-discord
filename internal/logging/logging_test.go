package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestSplitStdoutAndStderrRoutingAndRedaction(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	logger := New(&stdout, &stderr, slog.LevelDebug, "json").With(slog.String("component", "test"))

	logger.Debug("debug event", slog.String("api_token", "top-secret-1"))
	logger.Info("info event", slog.String("count", "3"))
	logger.Warn("warn event", slog.String("bot_password", "top-secret-2"))
	logger.Error("error event", slog.String("authorization", "Bot top-secret-3"))

	outStr := stdout.String()
	errStr := stderr.String()

	if !strings.Contains(outStr, "debug event") || !strings.Contains(outStr, "info event") {
		t.Errorf("expected debug and info on stdout, got: %s", outStr)
	}
	if strings.Contains(outStr, "warn event") || strings.Contains(outStr, "error event") {
		t.Errorf("did not expect warn or error on stdout, got: %s", outStr)
	}

	if !strings.Contains(errStr, "warn event") || !strings.Contains(errStr, "error event") {
		t.Errorf("expected warn and error on stderr, got: %s", errStr)
	}
	if strings.Contains(errStr, "debug event") || strings.Contains(errStr, "info event") {
		t.Errorf("did not expect debug or info on stderr, got: %s", errStr)
	}

	combined := outStr + errStr
	for _, secret := range []string{"top-secret-1", "top-secret-2", "top-secret-3"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("secret %q leaked into logs: %s", secret, combined)
		}
	}
	if !strings.Contains(combined, "[REDACTED]") {
		t.Errorf("expected [REDACTED] placeholder in logs: %s", combined)
	}
}

func TestTextFormatLevelFiltering(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	logger := New(&stdout, &stderr, slog.LevelInfo, "text").WithGroup("poll")

	logger.Debug("hidden debug")
	logger.Info("visible info")
	logger.Warn("visible warn")

	if strings.Contains(stdout.String(), "hidden debug") {
		t.Errorf("debug should have been filtered at INFO level: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "visible info") {
		t.Errorf("missing info on stdout: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "visible warn") {
		t.Errorf("missing warn on stderr: %s", stderr.String())
	}
}
