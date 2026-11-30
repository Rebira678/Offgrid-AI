package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"offgrid/internal/store/sqlstore"
)

func TestBackupBlobsFlagExclusion(t *testing.T) {
	db := opsDB(t)

	// Attach a small jpeg photo
	b := make([]byte, 100)
	copy(b, []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0})
	blobFile := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(blobFile, b, 0644); err != nil {
		t.Fatal(err)
	}

	code, putOut, errOut := runCLI(t, "", "store", "-db", db, "attach", "-task", "T1", "-file", blobFile)
	if code != 0 {
		t.Fatalf("attach failed: code %d, %s, %s", code, putOut, errOut)
	}

	// 1. Create a backup with -blobs=false
	code, out, errOut := runCLI(t, "", "backup", "create", "-db", db, "-blobs=false", "-quick")
	if code != 0 {
		t.Fatalf("backup create -blobs=false failed: code %d, %s, %s", code, out, errOut)
	}

	match := regexp.MustCompile(`backup (\S+)\n`).FindStringSubmatch(out)
	if len(match) < 2 {
		t.Fatalf("could not extract backup dir from: %s", out)
	}
	backupDir := match[1]

	// Check manifest
	manifestData, err := os.ReadFile(filepath.Join(backupDir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m sqlstore.BackupManifest
	if err := json.Unmarshal(manifestData, &m); err != nil {
		t.Fatal(err)
	}

	if m.Blobs.Included {
		t.Errorf("expected Blobs.Included == false, got true")
	}

	// Check that blobs folder doesn't exist in backup
	if _, err := os.Stat(filepath.Join(backupDir, "blobs")); !os.IsNotExist(err) {
		t.Errorf("expected blobs directory to not exist in backup, got err: %v", err)
	}

	// 2. Verify backup
	code, out, errOut = runCLI(t, "", "backup", "verify", backupDir)
	if code != 0 || !strings.Contains(out, "ok: ") {
		t.Fatalf("backup verify failed: %d, %s, %s", code, out, errOut)
	}

	// 3. Restore to a new db path
	restoredDB := filepath.Join(t.TempDir(), "restored.db")
	code, out, errOut = runCLI(t, "", "backup", "restore", "-from", backupDir, "-db", restoredDB)
	if code != 0 || !strings.Contains(out, "restored ") || !strings.Contains(out, " to ") {
		t.Fatalf("backup restore failed: %d, %s, %s", code, out, errOut)
	}
}
