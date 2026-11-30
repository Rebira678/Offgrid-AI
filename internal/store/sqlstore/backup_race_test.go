package sqlstore

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentBackupToSameDestinationCollision(t *testing.T) {
	ctx := context.Background()
	s := open(t, newDB(t), Options{})
	defer s.Close()

	for i := 0; i < 5; i++ {
		tk := mk(t, s, "Collision task")
		_, _ = s.AddNote(ctx, tk.ID, "note")
	}

	collisionDir := filepath.Join(t.TempDir(), "same-dest-backup")

	const racers = 4
	var successCount atomic.Int32
	var errorCount atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Backup(ctx, collisionDir, BackupOptions{Blobs: true, Deep: true})
			if err == nil {
				successCount.Add(1)
			} else {
				errorCount.Add(1)
			}
		}()
	}

	wg.Wait()

	// Exactly 1 must have succeeded, all others must have been refused
	if successCount.Load() != 1 {
		t.Fatalf("expected exactly 1 successful backup, got %d", successCount.Load())
	}
	if errorCount.Load() != racers-1 {
		t.Fatalf("expected %d refused collisions, got %d", racers-1, errorCount.Load())
	}

	// Verify the winner's backup is completely intact
	if _, err := VerifyBackup(ctx, collisionDir); err != nil {
		t.Fatalf("winner's backup failed verification: %v", err)
	}
}

func TestConcurrentBackupsToSeparateDestinations(t *testing.T) {
	ctx := context.Background()
	s := open(t, newDB(t), Options{})
	defer s.Close()

	for i := 0; i < 10; i++ {
		tk := mk(t, s, "Independent task")
		_, _ = s.AddNote(ctx, tk.ID, "note")
	}

	tmp := t.TempDir()
	const racers = 3
	var wg sync.WaitGroup
	errs := make([]error, racers)

	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			dest := filepath.Join(tmp, filepath.Join("dest", string(rune('a'+idx))))
			_, errs[idx] = s.Backup(ctx, dest, BackupOptions{Blobs: true, Deep: true})
		}(i)
	}

	wg.Wait()

	for idx, err := range errs {
		if err != nil {
			t.Fatalf("concurrent backup %d failed: %v", idx, err)
		}
	}
}
