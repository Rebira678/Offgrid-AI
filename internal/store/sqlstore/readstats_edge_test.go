package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReadStatsFileEdgeCases(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	// 1. Empty path returns error
	if _, err := ReadStatsFile(ctx, ""); err == nil {
		t.Errorf("expected error reading stats from empty path")
	}

	// 2. Non-existent path returns error
	if _, err := ReadStatsFile(ctx, filepath.Join(tmpDir, "missing.db")); err == nil {
		t.Errorf("expected error reading stats from non-existent file")
	}

	// 3. Directory path returns error
	dirPath := filepath.Join(tmpDir, "folder.db")
	if err := os.MkdirAll(dirPath, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStatsFile(ctx, dirPath); err == nil {
		t.Errorf("expected error reading stats from directory path")
	}

	// 4. Corrupted file (garbage header) returns error
	corruptFile := filepath.Join(tmpDir, "corrupted.db")
	if err := os.WriteFile(corruptFile, []byte("NOT_A_SQLITE_DATABASE_HEADER"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStatsFile(ctx, corruptFile); err == nil {
		t.Errorf("expected error reading stats from corrupted database header")
	}

	// 5. Fresh valid database with zero tasks has zero counts and matching latest schema
	validDB := filepath.Join(tmpDir, "fresh.db")
	st := open(t, validDB, Options{})
	st.Close()

	stats, err := ReadStatsFile(ctx, validDB)
	if err != nil {
		t.Fatalf("ReadStatsFile failed on valid fresh database: %v", err)
	}
	if stats.Ops != 0 {
		t.Errorf("expected 0 ops in fresh database, got %d", stats.Ops)
	}
	if stats.SchemaVersion != LatestSchemaVersion() {
		t.Errorf("expected SchemaVersion %d == LatestSchemaVersion %d", stats.SchemaVersion, LatestSchemaVersion())
	}
	if len(stats.TasksByStatus) != 0 {
		t.Errorf("expected empty TasksByStatus map on fresh database, got %+v", stats.TasksByStatus)
	}
}
