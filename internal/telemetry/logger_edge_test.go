package telemetry

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestFixedLoggerTruncationAndFiltering(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo)

	// 1. Long string in allowed key gets truncated to 64 bytes
	longVal := strings.Repeat("a", 100)
	logger.Info("long_string_test", "event", longVal, "unallowed_key", "secret_value")

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("invalid json: %v\nOutput: %s", err, buf.String())
	}

	if _, exists := line["unallowed_key"]; exists {
		t.Errorf("unallowed_key was not dropped")
	}

	eventVal, ok := line["event"].(string)
	if !ok || len(eventVal) != 64 {
		t.Errorf("expected event value truncated to 64 chars, got len %d: %q", len(eventVal), eventVal)
	}

	// 2. Multi-byte Unicode truncation safety (3-byte runes: ⚡ = 3 bytes)
	buf.Reset()
	unicodeVal := strings.Repeat("⚡", 30) // 90 bytes total
	logger.Info("unicode_test", "event", unicodeVal)

	line = map[string]any{}
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	uVal := line["event"].(string)
	if len(uVal) > 64 {
		t.Errorf("unicode value length %d exceeds 64 bytes", len(uVal))
	}

	// 3. Rejection of complex Any/Time attributes in custom fixed keys
	buf.Reset()
	logger.Info("complex_attr_test",
		"component", struct{ Foo string }{"bar"}, // KindAny rejected
		"count", 42,                                // KindInt64 accepted
		"ms", 1500*time.Millisecond,               // KindDuration accepted
	)

	line = map[string]any{}
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if _, exists := line["component"]; exists {
		t.Errorf("struct Any attribute should be rejected")
	}
	if line["count"].(float64) != 42 {
		t.Errorf("expected count=42, got %v", line["count"])
	}

	// 4. WithGroup does not nest or bypass key validation
	buf.Reset()
	groupedLogger := logger.WithGroup("nested_group")
	groupedLogger.Info("group_bypass_test", "event", "valid_event", "escaped_key", "val")

	line = map[string]any{}
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if _, exists := line["nested_group"]; exists {
		t.Errorf("WithGroup should be ignored by fixedHandler")
	}
	if _, exists := line["escaped_key"]; exists {
		t.Errorf("escaped_key should be filtered out")
	}
	if line["event"] != "valid_event" {
		t.Errorf("expected event=valid_event, got %v", line["event"])
	}
}

func TestFixedLoggerWithAttrsPreFiltering(t *testing.T) {
	var buf bytes.Buffer
	baseLogger := NewLogger(&buf, slog.LevelInfo)

	// Pre-apply attributes via With()
	subLogger := baseLogger.With("component", "syncer", "banned_key", "banned_value")
	subLogger.Info("sublogger_msg", "count", 10)

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if line["component"] != "syncer" {
		t.Errorf("expected component=syncer, got %v", line["component"])
	}
	if _, exists := line["banned_key"]; exists {
		t.Errorf("banned_key in With() was not pre-filtered")
	}
	if line["count"].(float64) != 10 {
		t.Errorf("expected count=10, got %v", line["count"])
	}
}
