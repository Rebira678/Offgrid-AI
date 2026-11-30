package sqlstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestConcurrentWritersDuringLiveBackup(t *testing.T) {
	ctx := context.Background()
	s := open(t, newDB(t), Options{})
	defer s.Close()

	backupDir := filepath.Join(t.TempDir(), "live-concurrency-backup")
	const numWriters = 10
	const writesPerWorker = 8

	var wg sync.WaitGroup
	stopWriters := make(chan struct{})

	// Start concurrent worker goroutines writing tasks, notes, and blobs
	for w := 0; w < numWriters; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < writesPerWorker; i++ {
				select {
				case <-stopWriters:
					return
				default:
				}
				title := fmt.Sprintf("Worker %d task %d", workerID, i)
				tk := mk(t, s, title)
				_, _ = s.AddNote(ctx, tk.ID, fmt.Sprintf("Note %d from worker %d", i, workerID))
				if i%2 == 0 {
					attach(t, s, tk.ID, jpeg(2048+workerID*100, byte(workerID)), "image/jpeg", fmt.Sprintf("p_%d_%d.jpg", workerID, i))
				}
				time.Sleep(5 * time.Millisecond)
			}
		}(w)
	}

	// Trigger backup mid-flight while concurrent writes are hitting the store
	time.Sleep(20 * time.Millisecond)
	m, err := s.Backup(ctx, backupDir, BackupOptions{Blobs: true, Deep: true})
	if err != nil {
		t.Fatalf("live backup failed during concurrent writes: %v", err)
	}

	close(stopWriters)
	wg.Wait()

	// Verify the backup manifest and verify it with VerifyBackup
	if m.Ops == 0 {
		t.Fatal("expected ops captured in backup")
	}
	verifiedManifest, err := VerifyBackup(ctx, backupDir)
	if err != nil {
		t.Fatalf("backup failed verification: %v", err)
	}
	if verifiedManifest.Ops != m.Ops {
		t.Errorf("manifest ops %d != verified ops %d", m.Ops, verifiedManifest.Ops)
	}
	if verifiedManifest.StateHash != m.StateHash {
		t.Errorf("manifest state hash %s != verified state hash %s", m.StateHash, verifiedManifest.StateHash)
	}

	// Ensure no partial directories were left
	partials, _ := filepath.Glob(backupDir + ".partial*")
	if len(partials) != 0 {
		t.Errorf("leftover partial directories found: %v", partials)
	}

	// Verify the backup can be restored into a clean scratch database
	scratchDB := filepath.Join(t.TempDir(), "restored.db")
	rep, err := Restore(ctx, backupDir, scratchDB, RestoreOptions{Force: true})
	if err != nil {
		t.Fatalf("failed restoring live backup: %v", err)
	}
	if rep.Manifest.Ops != m.Ops {
		t.Errorf("restored ops %d != backup ops %d", rep.Manifest.Ops, m.Ops)
	}
	_ = os.Remove(scratchDB)
}
