package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupBitFlipCorruptionMatrix(t *testing.T) {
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

	testOffsets := []struct {
		name   string
		offset int
	}{
		{"sqlite_header_magic", 2},
		{"file_format_version", 18},
		{"page_size_field", 16},
		{"change_counter", 24},
		{"first_page_data", 512},
		{"interior_btree_page", 1024},
		{"near_file_end", len(originalBytes) - 10},
	}

	for _, tc := range testOffsets {
		t.Run(tc.name, func(t *testing.T) {
			if tc.offset >= len(originalBytes) {
				t.Skip("offset exceeds file length")
			}
			corruptedDir := filepath.Join(t.TempDir(), "corrupt-"+tc.name)
			if err := copyBackupFolder(baseBackupDir, corruptedDir); err != nil {
				t.Fatalf("copy backup failed: %v", err)
			}

			// Flip one bit at tc.offset
			corruptDB := filepath.Join(corruptedDir, backupDBFile)
			b, err := os.ReadFile(corruptDB)
			if err != nil {
				t.Fatal(err)
			}
			b[tc.offset] ^= 0x01
			if err := os.WriteFile(corruptDB, b, 0o600); err != nil {
				t.Fatal(err)
			}

			// 1. VerifyBackup must fail
			if _, err := VerifyBackup(ctx, corruptedDir); err == nil {
				t.Errorf("VerifyBackup succeeded on bit-flipped %s at offset %d", tc.name, tc.offset)
			}

			// 2. Restore must refuse
			targetDB := filepath.Join(t.TempDir(), "target.db")
			if _, err := Restore(ctx, corruptedDir, targetDB, RestoreOptions{Force: true}); err == nil {
				t.Errorf("Restore succeeded on bit-flipped %s at offset %d", tc.name, tc.offset)
			}
		})
	}
}

func copyBackupFolder(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range ents {
		srcPath := filepath.Join(src, e.Name())
		dstPath := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyBackupFolder(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			data, err := os.ReadFile(srcPath)
			if err != nil {
				return err
			}
			if err := os.WriteFile(dstPath, data, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}
