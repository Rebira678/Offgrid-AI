package main

import (
	"strings"
	"testing"
)

func TestMetricsCustomThresholdFlags(t *testing.T) {
	db := opsDB(t)

	// 1. Run health with ultra-low stalled-after and queue-stale-after thresholds
	code, out, errOut := runCLI(t, "", "health", "-db", db,
		"-stalled-after", "1ns",
		"-queue-stale-after", "1ns",
		"-clock-skew", "1ns",
	)

	// On a database with no peers synced yet, sync_stalled does not fire (no peer files)
	// and clock_skew does not fire unless op is ahead of current time.
	// Healthy execution with valid custom threshold parsing:
	if code != 0 && code != 1 {
		t.Fatalf("expected code 0 or 1 for valid health flag parsing, got %d: %s %s", code, out, errOut)
	}

	// 2. Run metrics slo with custom thresholds
	code, out, errOut = runCLI(t, "", "metrics", "slo", "-db", db,
		"-stalled-after", "30m",
		"-queue-stale-after", "5m",
		"-clock-skew", "10m",
	)
	if code != 0 {
		t.Fatalf("metrics slo with custom flags failed: %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "Service levels") {
		t.Errorf("expected Service levels output with custom flags, got: %s", out)
	}
}
