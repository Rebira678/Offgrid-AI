package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupKeepBoundaryAndPreUpgradeProtection(t *testing.T) {
	db := opsDB(t)
	backups := db + ".backups"

	// 1. Negative keep is rejected with code 2
	code, _, errOut := runCLI(t, "", "backup", "create", "-db", db, "-keep", "-5")
	if code != 2 || !strings.Contains(errOut, "-keep cannot be negative") {
		t.Fatalf("expected code 2 with negative keep error, got %d: %s", code, errOut)
	}

	// 2. Create a simulated pre-upgrade backup folder with a manifest
	preUpgradeDir := filepath.Join(backups, "pre-upgrade-20260101T000000Z-v7-to-v8")
	if err := os.MkdirAll(preUpgradeDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(preUpgradeDir, "manifest.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. Create 3 manual backups with distinct timestamps
	for i := 0; i < 3; i++ {
		code, out, errOut := runCLI(t, "", "backup", "create", "-db", db, "-quick")
		if code != 0 {
			t.Fatalf("backup create %d failed: code %d, %s, %s", i, code, out, errOut)
		}
		time.Sleep(1100 * time.Millisecond) // ensure distinct timestamp in folder name
	}

	// Count initial folders
	ents, err := os.ReadDir(backups)
	if err != nil {
		t.Fatal(err)
	}
	backupCount := 0
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "backup-") {
			backupCount++
		}
	}
	if backupCount != 3 {
		t.Fatalf("expected 3 backups, found %d", backupCount)
	}

	// 4. Now create a 4th backup with -keep 2
	c4, out4, errOut4 := runCLI(t, "", "backup", "create", "-db", db, "-quick", "-keep", "2")
	if c4 != 0 {
		t.Fatalf("backup create with keep failed: %d, %s, %s", c4, out4, errOut4)
	}
	if !strings.Contains(out4, "removed") || !strings.Contains(out4, "keeping 2") {
		t.Fatalf("expected removal notice in output, got: %s", out4)
	}

	// Verify that exactly 2 backup-* folders remain
	ents, err = os.ReadDir(backups)
	if err != nil {
		t.Fatal(err)
	}
	backupCount = 0
	preUpgradeFound := false
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "backup-") {
			backupCount++
		}
		if e.Name() == "pre-upgrade-20260101T000000Z-v7-to-v8" {
			preUpgradeFound = true
		}
	}
	if backupCount != 2 {
		t.Fatalf("expected exactly 2 backups after prune, found %d", backupCount)
	}
	if !preUpgradeFound {
		t.Fatalf("pre-upgrade backup folder was unexpectedly pruned!")
	}
}
