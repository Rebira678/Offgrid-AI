package telemetry

import (
	"strings"
	"testing"
	"time"

	"offgrid/internal/jobqueue"
	"offgrid/internal/store/sqlstore"
)

func TestAlertsBoundaryMatrix(t *testing.T) {
	th := DefaultThresholds()
	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Helper to find alert by name
	evalAlert := func(s *Snapshot, name string) (bool, string) {
		for _, a := range Evaluate(s, th) {
			if a.Name == name {
				return a.Active, a.Detail
			}
		}
		t.Fatalf("alert %q not found in evaluate", name)
		return false, ""
	}

	// 1. sync_stalled boundary
	t.Run("sync_stalled_boundary", func(t *testing.T) {
		// Exactly at 15m: not stalled (> comparison)
		sSafe := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Peers: []PeerStatus{
				{Peer: "127.0.0.1:8001", LastOK: baseTime.Add(-th.SyncStalledAfter)},
			},
		}
		if active, _ := evalAlert(sSafe, "sync_stalled"); active {
			t.Errorf("expected inactive at exact threshold")
		}

		// 1 second past 15m: stalled
		sStalled := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Peers: []PeerStatus{
				{Peer: "127.0.0.1:8001", LastOK: baseTime.Add(-th.SyncStalledAfter - time.Second)},
			},
		}
		if active, detail := evalAlert(sStalled, "sync_stalled"); !active || !strings.Contains(detail, "127.0.0.1:8001") {
			t.Errorf("expected active alert past threshold, got %v: %s", active, detail)
		}
	})

	// 2. queue_backed_up boundary
	t.Run("queue_backed_up_boundary", func(t *testing.T) {
		// Queued count = 999 (under limit 1000)
		sUnder := &Snapshot{
			Now:        baseTime,
			StoreOK:    true,
			QueueKnown: true,
			Queue:      jobqueue.Stats{Queued: 999},
		}
		if active, _ := evalAlert(sUnder, "queue_backed_up"); active {
			t.Errorf("expected inactive when queued < maxQueued")
		}

		// Queued count = 1000 (at limit 1000)
		sAtLimit := &Snapshot{
			Now:        baseTime,
			StoreOK:    true,
			QueueKnown: true,
			Queue:      jobqueue.Stats{Queued: 1000},
		}
		if active, _ := evalAlert(sAtLimit, "queue_backed_up"); !active {
			t.Errorf("expected active when queued >= maxQueued")
		}

		// Ready age boundary: 15m vs 15m+1s
		sAgeSafe := &Snapshot{
			Now:           baseTime,
			StoreOK:       true,
			QueueKnown:    true,
			Queue:         jobqueue.Stats{Queued: 5},
			QueueReadyAge: th.QueueStaleAfter,
		}
		if active, _ := evalAlert(sAgeSafe, "queue_backed_up"); active {
			t.Errorf("expected inactive at exact stale threshold")
		}

		sAgeStale := &Snapshot{
			Now:           baseTime,
			StoreOK:       true,
			QueueKnown:    true,
			Queue:         jobqueue.Stats{Queued: 5},
			QueueReadyAge: th.QueueStaleAfter + time.Second,
		}
		if active, _ := evalAlert(sAgeStale, "queue_backed_up"); !active {
			t.Errorf("expected active when ready age > stale threshold")
		}
	})

	// 3. queue_dead_jobs boundary
	t.Run("queue_dead_jobs_boundary", func(t *testing.T) {
		sZero := &Snapshot{Now: baseTime, StoreOK: true, QueueKnown: true, Queue: jobqueue.Stats{Dead: 0}}
		if active, _ := evalAlert(sZero, "queue_dead_jobs"); active {
			t.Errorf("expected inactive with 0 dead jobs")
		}

		sOne := &Snapshot{Now: baseTime, StoreOK: true, QueueKnown: true, Queue: jobqueue.Stats{Dead: 1}}
		if active, _ := evalAlert(sOne, "queue_dead_jobs"); !active {
			t.Errorf("expected active with 1 dead job")
		}
	})

	// 4. clock_skew boundary
	t.Run("clock_skew_boundary", func(t *testing.T) {
		sSafe := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Stats:   sqlstore.ReadStats{Newest: baseTime.Add(th.ClockSkew)},
		}
		if active, _ := evalAlert(sSafe, "clock_skew"); active {
			t.Errorf("expected inactive at exact clock skew threshold")
		}

		sSkewed := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Stats:   sqlstore.ReadStats{Newest: baseTime.Add(th.ClockSkew + time.Second)},
		}
		if active, detail := evalAlert(sSkewed, "clock_skew"); !active || !strings.Contains(detail, "ahead of this clock") {
			t.Errorf("expected active clock skew alert, got %v: %s", active, detail)
		}
	})

	// 5. battery_clock_missing boundary
	t.Run("battery_clock_missing_boundary", func(t *testing.T) {
		sSane := &Snapshot{Now: EarliestSaneClock, StoreOK: true}
		if active, _ := evalAlert(sSane, "battery_clock_missing"); active {
			t.Errorf("expected inactive at EarliestSaneClock boundary")
		}

		sBefore := &Snapshot{Now: EarliestSaneClock.Add(-time.Second), StoreOK: true}
		if active, _ := evalAlert(sBefore, "battery_clock_missing"); !active {
			t.Errorf("expected active battery_clock_missing before EarliestSaneClock")
		}
	})

	// 6. disk_nearly_full boundary
	t.Run("disk_nearly_full_boundary", func(t *testing.T) {
		total := uint64(10 << 30) // 10 GB
		// Ratio = 10% (1 GB) and bytes = 1 GB (> 256 MiB): safe
		sSafe := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Volumes: map[string]Volume{"db": {Free: 1 << 30, Total: total}},
		}
		if active, _ := evalAlert(sSafe, "disk_nearly_full"); active {
			t.Errorf("expected inactive when free ratio >= 10%%")
		}

		// Ratio = 9.9%: alert
		sLowRatio := &Snapshot{
			Now:     baseTime,
			StoreOK: true,
			Volumes: map[string]Volume{"db": {Free: uint64(float64(total) * 0.09), Total: total}},
		}
		if active, _ := evalAlert(sLowRatio, "disk_nearly_full"); !active {
			t.Errorf("expected active disk_nearly_full when ratio < 10%%")
		}
	})

	// 7. blob_store_nearly_full boundary
	t.Run("blob_store_nearly_full_boundary", func(t *testing.T) {
		sSafe := &Snapshot{
			Now:          baseTime,
			StoreOK:      true,
			BlobsPresent: true,
			Volumes:      map[string]Volume{"blobs": {Free: th.BlobFreeBytes}},
		}
		if active, _ := evalAlert(sSafe, "blob_store_nearly_full"); active {
			t.Errorf("expected inactive at exact blob free threshold")
		}

		sLow := &Snapshot{
			Now:          baseTime,
			StoreOK:      true,
			BlobsPresent: true,
			Volumes:      map[string]Volume{"blobs": {Free: th.BlobFreeBytes - 1}},
		}
		if active, _ := evalAlert(sLow, "blob_store_nearly_full"); !active {
			t.Errorf("expected active blob_store_nearly_full below threshold")
		}
	})

	// 8. store_unreadable
	t.Run("store_unreadable", func(t *testing.T) {
		sOK := &Snapshot{Now: baseTime, StoreOK: true}
		if active, _ := evalAlert(sOK, "store_unreadable"); active {
			t.Errorf("expected inactive when StoreOK is true")
		}

		sBad := &Snapshot{Now: baseTime, StoreOK: false, StoreErrClass: "permission_denied"}
		if active, detail := evalAlert(sBad, "store_unreadable"); !active || !strings.Contains(detail, "permission_denied") {
			t.Errorf("expected active store_unreadable alert, got %v: %s", active, detail)
		}
	})
}
