package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRollbackOnCorruptedSourceReplay(t *testing.T) {
	ctx := context.Background()

	// 1. Create a live database with state
	liveStore, _ := freshStore(t)
	liveDB := liveStore.dbPath
	mk(t, liveStore, "Live task before restore")
	liveHash, err := liveStore.StateHash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	liveStore.Close()

	// 2. Create a backup, but tamper with its database file content so its verify/replay will fail
	s, backupDir := bigStore(t)
	_, err = s.Backup(ctx, backupDir, BackupOptions{Blobs: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	// Corrupt the backup's database file *after* creating it
	// (note: VerifyBackup will fail upfront, so nothing changes)
	dbInBackup := filepath.Join(backupDir, backupDBFile)
	data, _ := os.ReadFile(dbInBackup)
	data[len(data)-20] ^= 0xFF
	_ = os.WriteFile(dbInBackup, data, 0o600)

	// Attempt restore over liveDB
	_, err = Restore(ctx, backupDir, liveDB, RestoreOptions{Force: true})
	if err == nil {
		t.Fatal("expected restore failure on corrupted backup")
	}

	// 3. Verify liveDB was preserved and opens with exact original hash
	reopened, err := Open(ctx, liveDB, Options{MustExist: true})
	if err != nil {
		t.Fatalf("failed opening liveDB after rejected restore: %v", err)
	}
	defer reopened.Close()

	currentHash, err := reopened.StateHash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if currentHash != liveHash {
		t.Fatalf("live state hash changed after failed restore! got %s, want %s", currentHash, liveHash)
	}
}
