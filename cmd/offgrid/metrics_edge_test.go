package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMetricsCLIEdgeCases(t *testing.T) {
	db := opsDB(t)

	// 1. metrics print on valid database
	code, out, errOut := runCLI(t, "", "metrics", "print", "-db", db)
	if code != 0 {
		t.Fatalf("metrics print failed: code %d, %s, %s", code, out, errOut)
	}
	if !strings.Contains(out, "offgrid_store_ops") {
		t.Errorf("missing offgrid_store_ops in metrics print output: %s", out)
	}

	// 2. metrics print without -db and no env
	code, _, errOut = runCLI(t, "", "metrics", "print")
	if code != 2 || !strings.Contains(errOut, "error: no database") {
		t.Fatalf("expected code 2 with no database error, got %d: %s", code, errOut)
	}

	// 3. metrics slo output
	code, out, errOut = runCLI(t, "", "metrics", "slo", "-db", db)
	if code != 0 {
		t.Fatalf("metrics slo failed: code %d, %s, %s", code, out, errOut)
	}
	if !strings.Contains(out, "Service levels") || !strings.Contains(out, "Convergence") {
		t.Errorf("expected Service levels output in slo command, got: %s", out)
	}

	// 4. metrics rules output
	code, out, errOut = runCLI(t, "", "metrics", "rules")
	if code != 0 {
		t.Fatalf("metrics rules failed: code %d, %s, %s", code, out, errOut)
	}
	if !strings.Contains(out, "groups:") || !strings.Contains(out, "name: offgrid") {
		t.Errorf("expected Prometheus rules YAML output, got: %s", out)
	}

	// 5. unknown metrics subcommand
	code, _, errOut = runCLI(t, "", "metrics", "unknown")
	if code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("expected code 2 for unknown metrics subcommand, got %d: %s", code, errOut)
	}
}

func TestHealthCLIEdgeCases(t *testing.T) {
	db := opsDB(t)

	// 1. health on healthy database
	code, out, errOut := runCLI(t, "", "health", "-db", db)
	if code != 0 {
		t.Fatalf("health failed on healthy db: code %d, %s, %s", code, out, errOut)
	}
	if !strings.Contains(out, "ok: no alert is firing") {
		t.Errorf("expected clean health report, got: %s", out)
	}

	// 2. health -json on healthy database
	code, out, errOut = runCLI(t, "", "health", "-db", db, "-json")
	if code != 0 {
		t.Fatalf("health -json failed: code %d, %s, %s", code, out, errOut)
	}
	var res struct {
		OK     bool  `json:"ok"`
		Firing []any `json:"firing"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("health -json output is not valid json: %v\nOutput: %s", err, out)
	}
	if !res.OK || len(res.Firing) != 0 {
		t.Errorf("expected OK=true and 0 firing alerts, got %+v", res)
	}

	// 3. health on missing database trips store_unreadable alert (exit code 1)
	missingDB := filepath.Join(t.TempDir(), "nonexistent.db")
	code, out, _ = runCLI(t, "", "health", "-db", missingDB)
	if code != 1 {
		t.Fatalf("expected code 1 when alert is firing on missing db, got %d", code)
	}
	if !strings.Contains(out, "FIRING store_unreadable") {
		t.Errorf("expected FIRING store_unreadable in output: %s", out)
	}
}
