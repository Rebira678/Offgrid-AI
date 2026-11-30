package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupCLIEdges(t *testing.T) {
	tmp := t.TempDir()
	db := filepath.Join(tmp, "edge.db")

	// 1. offgrid backup help
	code, out, _ := runCLI(t, "", "backup", "help")
	if code != 0 || !strings.Contains(out, "offgrid backup:") {
		t.Fatalf("expected backup help output, got code %d out %q", code, out)
	}

	// 2. unknown backup subcommand
	code, _, errOut := runCLI(t, "", "backup", "bogus")
	if code != 2 || !strings.Contains(errOut, "unknown backup command") {
		t.Fatalf("expected code 2 for unknown backup command, got %d: %s", code, errOut)
	}

	// 3. backup verify on nonexistent directory
	code, _, errOut = runCLI(t, "", "backup", "verify", filepath.Join(tmp, "nonexistent"))
	if code != 1 {
		t.Fatalf("expected code 1 on verifying nonexistent dir, got %d: %s", code, errOut)
	}

	// 4. backup restore with missing flags
	code, _, errOut = runCLI(t, "", "backup", "restore")
	if code != 2 || !strings.Contains(errOut, "-from") {
		t.Fatalf("expected usage error with missing -from, got %d: %s", code, errOut)
	}

	code, _, errOut = runCLI(t, "", "backup", "restore", "-from", filepath.Join(tmp, "any"))
	if code != 2 || !strings.Contains(errOut, "-db") {
		t.Fatalf("expected usage error with missing -db, got %d: %s", code, errOut)
	}

	// 5. backup list on empty/nonexistent DB
	code, out, _ = runCLI(t, "", "backup", "list", "-db", db)
	if code != 0 || !strings.Contains(out, "no backups") {
		t.Fatalf("expected 'no backups' message on fresh db, got %d: %s", code, out)
	}
}

func TestDiagCLIEdges(t *testing.T) {
	tmp := t.TempDir()
	db := opsDB(t)

	// 1. diag help
	code, out, _ := runCLI(t, "", "diag", "-h")
	if (code != 0 && code != 2) || !strings.Contains(out, "diag") {
		t.Fatalf("unexpected code or output for diag help: %d %q", code, out)
	}

	// 2. diag with explicit -out zip path
	customOut := filepath.Join(tmp, "custom-support-bundle.zip")
	code, out, errOut := runCLI(t, "", "diag", "-db", db, "-out", customOut)
	if code != 0 {
		t.Fatalf("diag with -out failed: %d: %s %s", code, out, errOut)
	}
	if fi, err := os.Stat(customOut); err != nil || fi.Size() == 0 {
		t.Fatalf("expected non-empty zip at custom -out path: %v", err)
	}

	// 3. diag with nonexistent database still builds a report mentioning the error
	missingDB := filepath.Join(tmp, "missing.db")
	missingOut := filepath.Join(tmp, "missing-bundle.zip")
	code, out, errOut = runCLI(t, "", "diag", "-db", missingDB, "-out", missingOut)
	if code != 0 {
		t.Fatalf("diag on missing db failed: %d: %s %s", code, out, errOut)
	}
	if fi, err := os.Stat(missingOut); err != nil || fi.Size() == 0 {
		t.Fatalf("expected zip generated for missing db diag: %v", err)
	}
}

func TestInitCLIEdges(t *testing.T) {
	tmp := t.TempDir()

	// 1. init with invalid profile name
	code, _, errOut := runCLI(t, "", "init", "-dir", filepath.Join(tmp, "node1"), "-profile", "invalid-profile", "-yes")
	if code != 2 || !strings.Contains(errOut, "profile") {
		t.Fatalf("expected invalid profile error, got %d: %s", code, errOut)
	}

	// 2. init with custom valid profile (light vs full)
	nodeDir := filepath.Join(tmp, "node-light")
	code, out, errOut := runCLI(t, "", "init", "-dir", nodeDir, "-profile", "light", "-label", "Sensor 01", "-yes")
	if code != 0 {
		t.Fatalf("init with profile light failed: %d: %s %s", code, out, errOut)
	}
	envBytes, err := os.ReadFile(filepath.Join(nodeDir, "offgrid.env"))
	if err != nil || !strings.Contains(string(envBytes), "OFFGRID_PROFILE=light") {
		t.Fatalf("expected OFFGRID_PROFILE=light in env file, got: %s", string(envBytes))
	}
}
