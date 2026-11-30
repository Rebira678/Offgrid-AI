package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestRestoreLockContentionRejection(t *testing.T) {
	ctx := context.Background()

	// 1. Create a valid backup
	s, backupDir := bigStore(t)
	_, err := s.Backup(ctx, backupDir, BackupOptions{Blobs: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	// 2. Create target database
	targetStore, _ := freshStore(t)
	targetDB := targetStore.dbPath
	mk(t, targetStore, "Target Task")
	targetStore.Close()

	// 3. Hold an active transaction on targetDB
	conn, err := sql.Open(driverName, dsn(targetDB))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Read inside tx to hold reader lock
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks`).Scan(&count); err != nil {
		t.Fatal(err)
	}

	// 4. Attempting restore over active database must be refused with ErrInUse
	_, err = Restore(ctx, backupDir, targetDB, RestoreOptions{Force: true})
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("expected ErrInUse on active target database, got: %v", err)
	}

	// 5. Commit/Rollback tx and close conn
	_ = tx.Rollback()
	_ = conn.Close()

	// 6. Now restore must succeed
	if _, err := Restore(ctx, backupDir, targetDB, RestoreOptions{Force: true}); err != nil {
		t.Fatalf("restore failed after releasing lock: %v", err)
	}
}
