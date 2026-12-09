package logging

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
)

// New creates a structured slog.Logger that routes DEBUG and INFO records to
// stdout, and WARN and ERROR records to stderr. Sensitive attribute keys are
// automatically redacted.
func New(stdout, stderr io.Writer, level slog.Level, format string) *slog.Logger {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	mu := &sync.Mutex{}
	outWriter := &lockedWriter{mu: mu, w: stdout}
	errWriter := &lockedWriter{mu: mu, w: stderr}

	opts := &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactSensitiveAttrs,
	}

	var outHandler, errHandler slog.Handler
	if strings.EqualFold(format, "json") {
		outHandler = slog.NewJSONHandler(outWriter, opts)
		errHandler = slog.NewJSONHandler(errWriter, opts)
	} else {
		outHandler = slog.NewTextHandler(outWriter, opts)
		errHandler = slog.NewTextHandler(errWriter, opts)
	}

	return slog.New(&splitHandler{
		level: level,
		out:   outHandler,
		err:   errHandler,
	})
}

type splitHandler struct {
	level slog.Level
	out   slog.Handler
	err   slog.Handler
}

func (h *splitHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *splitHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		return h.err.Handle(ctx, r)
	}
	return h.out.Handle(ctx, r)
}

func (h *splitHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &splitHandler{
		level: h.level,
		out:   h.out.WithAttrs(attrs),
		err:   h.err.WithAttrs(attrs),
	}
}

func (h *splitHandler) WithGroup(name string) slog.Handler {
	return &splitHandler{
		level: h.level,
		out:   h.out.WithGroup(name),
		err:   h.err.WithGroup(name),
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (lw *lockedWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.w.Write(p)
}

func redactSensitiveAttrs(_ []string, a slog.Attr) slog.Attr {
	k := strings.ToLower(a.Key)
	if strings.Contains(k, "token") ||
		strings.Contains(k, "password") ||
		strings.Contains(k, "secret") ||
		strings.Contains(k, "authorization") {
		return slog.String(a.Key, "[REDACTED]")
	}
	return a
}
