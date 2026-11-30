package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupTruncationMatrix(t *testing.T) {
	ctx := context.Background()
	s, baseBackupDir := bigStore(t)
	_, err := s.Backup(ctx, baseBackupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatalf("failed creating initial backup: %v", err)
	}
	s.Close()

	dbFile := filepath.Join(baseBackupDir, backupDBFile)
	originalBytes, err := os.ReadFile(dbFile)
	if err != nil {
		t.Fatal(err)
	}

	truncations := []struct {
		name string
		size int
	}{
		{"zero_bytes", 0},
		{"partial_header_16_bytes", 16},
		{"header_only_100_bytes", 100},
		{"half_length", len(originalBytes) / 2},
		{"one_byte_short", len(originalBytes) - 1},
	}

	for _, tc := range truncations {
		t.Run(tc.name, func(t *testing.T) {
			corruptedDir := filepath.Join(t.TempDir(), "trunc-"+tc.name)
			if err := copyBackupFolder(baseBackupDir, corruptedDir); err != nil {
				t.Fatalf("copy backup failed: %v", err)
			}

			corruptDB := filepath.Join(corruptedDir, backupDBFile)
			if err := os.WriteFile(corruptDB, originalBytes[:tc.size], 0o600); err != nil {
				t.Fatal(err)
			}

			// 1. VerifyBackup must catch truncation
			if _, err := VerifyBackup(ctx, corruptedDir); err == nil {
				t.Errorf("VerifyBackup accepted truncated database (%s, size %d)", tc.name, tc.size)
			}

			// 2. Restore must refuse
			targetDB := filepath.Join(t.TempDir(), "target.db")
			if _, err := Restore(ctx, corruptedDir, targetDB, RestoreOptions{Force: true}); err == nil {
				t.Errorf("Restore accepted truncated database (%s, size %d)", tc.name, tc.size)
			}
		})
	}
}

func TestBackupDatabaseReplacedWithDirectoryOrMissing(t *testing.T) {
	ctx := context.Background()
	s, baseBackupDir := bigStore(t)
	_, err := s.Backup(ctx, baseBackupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	// 1. Missing offgrid.db
	dirMissing := filepath.Join(t.TempDir(), "missing-db")
	_ = copyBackupFolder(baseBackupDir, dirMissing)
	_ = os.Remove(filepath.Join(dirMissing, backupDBFile))
	if _, err := VerifyBackup(ctx, dirMissing); err == nil {
		t.Fatal("expected error on missing offgrid.db in backup")
	}

	// 2. offgrid.db is a directory
	dirDir := filepath.Join(t.TempDir(), "dir-db")
	_ = copyBackupFolder(baseBackupDir, dirDir)
	_ = os.Remove(filepath.Join(dirDir, backupDBFile))
	_ = os.Mkdir(filepath.Join(dirDir, backupDBFile), 0o700)
	if _, err := VerifyBackup(ctx, dirDir); err == nil {
		t.Fatal("expected error when offgrid.db is a folder")
	}
}
