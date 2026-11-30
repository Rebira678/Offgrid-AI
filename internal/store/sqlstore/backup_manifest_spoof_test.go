package sqlstore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupManifestFieldTamperingAndSpoofing(t *testing.T) {
	ctx := context.Background()
	s, baseBackupDir := bigStore(t)
	mOriginal, err := s.Backup(ctx, baseBackupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	manifestPath := filepath.Join(baseBackupDir, backupManifest)
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}

	tamperTests := []struct {
		name   string
		mutate func(m *BackupManifest)
	}{
		{"lying_ops_count_higher", func(m *BackupManifest) { m.Ops += 10 }},
		{"lying_ops_count_lower", func(m *BackupManifest) { m.Ops -= 1 }},
		{"spoofed_schema_version", func(m *BackupManifest) { m.SchemaVersion = 1 }},
		{"altered_state_hash", func(m *BackupManifest) {
			m.StateHash = "0000000000000000000000000000000000000000000000000000000000000000"
		}},
		{"tampered_db_sha256", func(m *BackupManifest) {
			m.DBSHA256 = "1111111111111111111111111111111111111111111111111111111111111111"
		}},
		{"altered_db_bytes", func(m *BackupManifest) { m.DBBytes += 1024 }},
		{"spoofed_blob_count", func(m *BackupManifest) { m.Blobs.Count += 1 }},
		{"spoofed_blob_bytes", func(m *BackupManifest) { m.Blobs.Bytes -= 10 }},
	}

	for _, tc := range tamperTests {
		t.Run(tc.name, func(t *testing.T) {
			corruptedDir := filepath.Join(t.TempDir(), "corrupt-manifest-"+tc.name)
			_ = copyBackupFolder(baseBackupDir, corruptedDir)

			var m BackupManifest
			if err := json.Unmarshal(rawManifest, &m); err != nil {
				t.Fatal(err)
			}
			tc.mutate(&m)
			j, _ := json.MarshalIndent(m, "", "  ")
			if err := os.WriteFile(filepath.Join(corruptedDir, backupManifest), j, 0o600); err != nil {
				t.Fatal(err)
			}

			// VerifyBackup must detect the discrepancy
			if _, err := VerifyBackup(ctx, corruptedDir); err == nil {
				t.Errorf("VerifyBackup accepted manifest with %s (original ops %d, hash %s)", tc.name, mOriginal.Ops, mOriginal.StateHash)
			}
		})
	}
}
