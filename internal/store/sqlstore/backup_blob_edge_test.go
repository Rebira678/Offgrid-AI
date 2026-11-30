package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupBlobTamperingAndCorruptionEdges(t *testing.T) {
	ctx := context.Background()
	s, baseBackupDir := bigStore(t)
	m, err := s.Backup(ctx, baseBackupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	if m.Blobs.Count == 0 {
		t.Fatal("expected blobs in backup")
	}

	// Locate the first blob file
	var targetBlob string
	_ = filepath.Walk(filepath.Join(baseBackupDir, backupBlobsDir), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && targetBlob == "" {
			targetBlob = p
		}
		return nil
	})
	if targetBlob == "" {
		t.Fatal("no blob file found in backup")
	}

	relBlob, _ := filepath.Rel(baseBackupDir, targetBlob)

	t.Run("altered_single_byte", func(t *testing.T) {
		corruptedDir := filepath.Join(t.TempDir(), "corrupt-blob-byte")
		_ = copyBackupFolder(baseBackupDir, corruptedDir)
		blobPath := filepath.Join(corruptedDir, relBlob)
		data, _ := os.ReadFile(blobPath)
		data[len(data)/2] ^= 0x55
		_ = os.WriteFile(blobPath, data, 0o600)

		if _, err := VerifyBackup(ctx, corruptedDir); err == nil || !strings.Contains(err.Error(), "do not match its name") {
			t.Fatalf("expected 'do not match its name' error, got: %v", err)
		}
	})

	t.Run("truncated_zero_byte_blob", func(t *testing.T) {
		corruptedDir := filepath.Join(t.TempDir(), "corrupt-blob-zero")
		_ = copyBackupFolder(baseBackupDir, corruptedDir)
		blobPath := filepath.Join(corruptedDir, relBlob)
		_ = os.WriteFile(blobPath, []byte{}, 0o600)

		if _, err := VerifyBackup(ctx, corruptedDir); err == nil || !strings.Contains(err.Error(), "do not match its name") {
			t.Fatalf("expected 'do not match its name' error on zero-byte blob, got: %v", err)
		}
	})

	t.Run("missing_blob_file", func(t *testing.T) {
		corruptedDir := filepath.Join(t.TempDir(), "corrupt-blob-missing")
		_ = copyBackupFolder(baseBackupDir, corruptedDir)
		blobPath := filepath.Join(corruptedDir, relBlob)
		_ = os.Remove(blobPath)

		if _, err := VerifyBackup(ctx, corruptedDir); err == nil {
			t.Fatal("expected error on missing blob file")
		}
	})

	t.Run("extra_untracked_blob_file", func(t *testing.T) {
		corruptedDir := filepath.Join(t.TempDir(), "corrupt-blob-extra")
		_ = copyBackupFolder(baseBackupDir, corruptedDir)
		extraDir := filepath.Join(corruptedDir, backupBlobsDir, "ee")
		_ = os.MkdirAll(extraDir, 0o700)
		_ = os.WriteFile(filepath.Join(extraDir, strings.Repeat("0", 62)), []byte("extraneous"), 0o600)

		if _, err := VerifyBackup(ctx, corruptedDir); err == nil {
			t.Fatal("expected error on untracked extra blob file in backup")
		}
	})
}
