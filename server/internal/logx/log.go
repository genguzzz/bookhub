// Package logx is the one logger setup: slog text output with a module attribute.
// Rules: every failure that reaches a user leaves one line saying what failed and why;
// secrets never appear (log "set, N chars" instead).
package logx

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

var level = new(slog.LevelVar)

func Setup(lvl string) {
	switch strings.ToLower(lvl) {
	case "debug":
		level.Set(slog.LevelDebug)
	case "warn":
		level.Set(slog.LevelWarn)
	default:
		level.Set(slog.LevelInfo)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

// Logger returns a logger for a module, e.g. logx.Logger("scan"). Safe to call at package init:
// it resolves the handler configured by Setup at log time.
func Logger(module string) *slog.Logger {
	return slog.New(lazy{}).With("mod", module)
}

// lazy delegates to the default handler current at call time.
type lazy struct {
	attrs []slog.Attr
	group string
}

func (l lazy) h() slog.Handler {
	h := slog.Default().Handler()
	if len(l.attrs) > 0 {
		h = h.WithAttrs(l.attrs)
	}
	if l.group != "" {
		h = h.WithGroup(l.group)
	}
	return h
}

func (l lazy) Enabled(ctx context.Context, lv slog.Level) bool { return l.h().Enabled(ctx, lv) }
func (l lazy) Handle(ctx context.Context, r slog.Record) error { return l.h().Handle(ctx, r) }
func (l lazy) WithAttrs(a []slog.Attr) slog.Handler {
	return lazy{attrs: append(append([]slog.Attr{}, l.attrs...), a...), group: l.group}
}
func (l lazy) WithGroup(g string) slog.Handler { return lazy{attrs: l.attrs, group: g} }

// Secret describes a secret without revealing it.
func Secret(s string) string {
	if s == "" {
		return "unset"
	}
	return "set, " + itoa(len(s)) + " chars"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
