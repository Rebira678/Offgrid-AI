package sqlstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupEdgeCases(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Attempting to open a nonexistent database with MustExist fails
	missingDB := filepath.Join(tmp, "missing.db")
	_, err := Open(ctx, missingDB, Options{MustExist: true})
	if err == nil {
		t.Fatal("expected error opening nonexistent database, got nil")
	}

	// 2. Backup to an existing destination folder fails (never overwrites)
	s, backupDir := bigStore(t)
	defer s.Close()

	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = s.Backup(ctx, backupDir, BackupOptions{})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected 'already exists' error on duplicate backup dir, got: %v", err)
	}
}

func TestVerifyBackupCorruptedManifest(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "backup-bad")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. Missing manifest.json
	if _, err := VerifyBackup(ctx, dir); err == nil {
		t.Fatal("expected error on missing manifest.json, got nil")
	}

	// 2. Corrupted manifest.json (not valid json)
	manifestPath := filepath.Join(dir, backupManifest)
	if err := os.WriteFile(manifestPath, []byte("not valid json {"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(ctx, dir); err == nil {
		t.Fatal("expected error on corrupted manifest.json, got nil")
	}

	// 3. Unsupported backup format version (e.g. format: 999)
	futureManifest := BackupManifest{
		Format:        999,
		Created:       time.Now().UTC(),
		Node:          "node-test",
		SchemaVersion: 8,
		Ops:           1,
		DBBytes:       1024,
		DBSHA256:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	raw, _ := json.Marshal(futureManifest)
	if err := os.WriteFile(manifestPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(ctx, dir); err == nil || !strings.Contains(err.Error(), "format 999") {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestRestoreEdgeValidation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Restore from nonexistent directory
	if _, err := Restore(ctx, filepath.Join(tmp, "missing-dir"), filepath.Join(tmp, "target.db"), RestoreOptions{}); err == nil {
		t.Fatal("expected error restoring from nonexistent directory, got nil")
	}

	// 2. Create a valid backup
	s, backupDir := bigStore(t)
	m, err := s.Backup(ctx, backupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	if m.Ops == 0 {
		t.Fatal("expected ops in backup")
	}
	s.Close()

	// 3. Restore without force when destination exists
	otherStore, _ := freshStore(t)
	targetDB := otherStore.dbPath
	otherStore.Close()

	if _, err := Restore(ctx, backupDir, targetDB, RestoreOptions{Force: false}); !errors.Is(err, ErrRestoreExists) {
		t.Fatalf("expected ErrRestoreExists without -force, got: %v", err)
	}

	// 4. Force restore over existing file succeeds and preserves old database copy
	rep, err := Restore(ctx, backupDir, targetDB, RestoreOptions{Force: true})
	if err != nil {
		t.Fatalf("expected force restore to succeed, got: %v", err)
	}
	if rep.KeptAt == "" || !strings.HasPrefix(rep.KeptAt, targetDB+".before-restore-") {
		t.Fatalf("expected before-restore archive path in report, got: %+v", rep)
	}
}

func TestSweepStalePartials(t *testing.T) {
	tmp := t.TempDir()
	backupsDir := filepath.Join(tmp, "db.backups")
	_ = os.MkdirAll(backupsDir, 0o700)

	// Create a simulated stale .partial directory
	stalePartial := filepath.Join(backupsDir, "backup-20260101T000000Z.partial")
	_ = os.MkdirAll(stalePartial, 0o700)
	_ = os.WriteFile(filepath.Join(stalePartial, "partial-file.tmp"), []byte("garbage"), 0o600)

	// Calling SweepPartialBackups should clean it up
	n, err := SweepPartialBackups(backupsDir)
	if err != nil {
		t.Fatalf("SweepPartialBackups failed: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 swept partial, got %d", n)
	}
	if _, err := os.Stat(stalePartial); !os.IsNotExist(err) {
		t.Errorf("expected stale partial to be removed, got err: %v", err)
	}
}
