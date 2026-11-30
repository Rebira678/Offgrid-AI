package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitValidationEdges(t *testing.T) {
	tmp := t.TempDir()

	// 1. Invalid profile
	code, _, errOut := runCLI(t, "", "init", "-dir", filepath.Join(tmp, "n1"), "-profile", "invalid", "-yes")
	if code != 2 || !strings.Contains(errOut, "profile must be full or light") {
		t.Fatalf("expected code 2 on invalid profile, got %d: %s", code, errOut)
	}

	// 2. Illegal shell characters or spaces in dir
	code, _, errOut = runCLI(t, "", "init", "-dir", filepath.Join(tmp, "space dir"), "-yes")
	if code != 2 || !strings.Contains(errOut, "has a space or a shell character") {
		t.Fatalf("expected code 2 on spaced dir, got %d: %s", code, errOut)
	}

	code, _, errOut = runCLI(t, "", "init", "-dir", filepath.Join(tmp, "dir$var"), "-yes")
	if code != 2 || !strings.Contains(errOut, "has a space or a shell character") {
		t.Fatalf("expected code 2 on shell character dir, got %d: %s", code, errOut)
	}

	// 3. Invalid user (empty or spaces)
	code, _, errOut = runCLI(t, "", "init", "-dir", filepath.Join(tmp, "n2"), "-user", "bad user", "-yes")
	if code != 2 || !strings.Contains(errOut, "-user must be one account name") {
		t.Fatalf("expected code 2 on invalid user, got %d: %s", code, errOut)
	}
}

func TestInitCorruptedKeyRefusal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	// Pre-create a corrupted device.key (e.g. invalid base64 or garbage data)
	keyPath := filepath.Join(dir, "device.key")
	if err := os.WriteFile(keyPath, []byte("NOT_A_VALID_KEY_BLOB_GARBAGE"), 0600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI(t, "", "init", "-dir", dir, "-yes")
	if code != 1 || !strings.Contains(errOut, "device key") {
		t.Fatalf("expected code 1 on corrupted key, got %d: %s", code, errOut)
	}

	// offgrid.db should NOT have been created
	if _, err := os.Stat(filepath.Join(dir, "offgrid.db")); !os.IsNotExist(err) {
		t.Fatalf("offgrid.db should not be created if key load fails")
	}
}

func TestInitInteractiveStdinDefaultsAndIdempotency(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")

	// Simulate interactive input where user presses Enter (3 newlines) for all prompts
	stdinInput := "\n\n\n"
	code, out, errOut := runCLI(t, stdinInput, "init", "-dir", dir)
	if code != 0 {
		t.Fatalf("interactive init with defaults failed: code %d, %s, %s", code, out, errOut)
	}
	if !strings.Contains(out, "Setting up Offgrid") || !strings.Contains(out, "founder") {
		t.Fatalf("expected founder setup in output, got: %s", out)
	}

	// Check files created
	if _, err := os.Stat(filepath.Join(dir, "device.key")); err != nil {
		t.Fatalf("device.key missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "offgrid.db")); err != nil {
		t.Fatalf("offgrid.db missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "offgrid.env")); err != nil {
		t.Fatalf("offgrid.env missing: %v", err)
	}

	// Rerun init with -yes on the same dir: must be idempotent and report keeping existing resources
	code, rerunOut, rerunErr := runCLI(t, "", "init", "-dir", dir, "-yes")
	if code != 0 {
		t.Fatalf("rerun init failed: %d, %s, %s", code, rerunOut, rerunErr)
	}
	if !strings.Contains(rerunOut, "kept the existing device key") {
		t.Fatalf("expected kept existing device key, got: %s", rerunOut)
	}
	if !strings.Contains(rerunOut, "kept the existing database") {
		t.Fatalf("expected kept existing database, got: %s", rerunOut)
	}
	if !strings.Contains(rerunOut, "offgrid.env") || !strings.Contains(rerunOut, "kept the existing") {
		t.Fatalf("expected kept existing offgrid.env, got: %s", rerunOut)
	}
}
