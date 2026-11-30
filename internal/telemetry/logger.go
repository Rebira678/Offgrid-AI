package telemetry

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

// fixedKeys are the only attribute keys a log line may carry. A key outside the list is dropped, and string
// values are cut short: a line cannot grow without bound or carry a task's text under a new name.
var fixedKeys = map[string]bool{
	"component": true, "event": true, "peer": true, "class": true, "alert": true, "count": true,
	"pulled": true, "pushed": true, "ms": true, "state": true, "version": true, "code": true,
}

// FixedKeys lists the allowed keys.
func FixedKeys() []string {
	out := make([]string, 0, len(fixedKeys))
	for k := range fixedKeys {
		out = append(out, k)
	}
	return out
}

const maxValue = 64

// NewLogger returns a JSON slog logger to w that writes the standard keys (time, level, msg) plus only the fixed
// keys above. Messages are meant to be constant words; put changing data in a fixed key.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(&fixedHandler{inner: slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})})
}

type fixedHandler struct{ inner slog.Handler }

func (h *fixedHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *fixedHandler) Handle(ctx context.Context, r slog.Record) error {
	n := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		if fa, ok := clean(a); ok {
			n.AddAttrs(fa)
		}
		return true
	})
	return h.inner.Handle(ctx, n)
}

func (h *fixedHandler) WithAttrs(as []slog.Attr) slog.Handler {
	var keep []slog.Attr
	for _, a := range as {
		if fa, ok := clean(a); ok {
			keep = append(keep, fa)
		}
	}
	return &fixedHandler{inner: h.inner.WithAttrs(keep)}
}

// WithGroup ignores groups: nested keys would escape the list.
func (h *fixedHandler) WithGroup(string) slog.Handler { return h }

func clean(a slog.Attr) (slog.Attr, bool) {
	if !fixedKeys[a.Key] {
		return a, false
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		s := v.String()
		if len(s) > maxValue {
			s = strings.ToValidUTF8(s[:maxValue], "")
		}
		return slog.String(a.Key, s), true
	case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool, slog.KindDuration:
		return slog.Attr{Key: a.Key, Value: v}, true
	}
	return a, false // groups, any, time: not allowed
}
