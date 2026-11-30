package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestErrClassClassification(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, "none"},
		{os.ErrNotExist, "missing"},
		{errors.New("open /tmp/db.sqlite: no such file or directory"), "missing"},
		{errors.New("database file does not exist"), "missing"},
		{errors.New("sqlite3: database is locked"), "locked"},
		{errors.New("sqlite3: database is BUSY"), "locked"},
		{errors.New("permission denied"), "other"},
		{errors.New("disk i/o error"), "other"},
	}

	for _, tc := range cases {
		got := errClass(tc.err)
		if got != tc.want {
			t.Errorf("errClass(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestCountBlobsValidAndInvalidEntries(t *testing.T) {
	tmpDir := t.TempDir()
	blobsDir := filepath.Join(tmpDir, "test.db.blobs")
	if err := os.MkdirAll(blobsDir, 0700); err != nil {
		t.Fatal(err)
	}

	// 1. Valid blob: 2-char subfolder + 62-char file = 64-char hex
	sub1 := filepath.Join(blobsDir, "ab")
	if err := os.MkdirAll(sub1, 0700); err != nil {
		t.Fatal(err)
	}
	validHashFile := filepath.Join(sub1, strings.Repeat("0", 62))
	blobData := []byte("hello-blob-data")
	if err := os.WriteFile(validHashFile, blobData, 0600); err != nil {
		t.Fatal(err)
	}

	// 2. Invalid blob file in valid subfolder (not 64 hex chars)
	invalidFile := filepath.Join(sub1, "invalid_hash.txt")
	if err := os.WriteFile(invalidFile, []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}

	// 3. Subfolder that is not 2 chars
	subBad := filepath.Join(blobsDir, "abc")
	if err := os.MkdirAll(subBad, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subBad, strings.Repeat("0", 61)), []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}

	// 4. File in root blobs folder (not in 2-char subfolder)
	if err := os.WriteFile(filepath.Join(blobsDir, "orphan.txt"), []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}

	files, bytes := countBlobs(blobsDir)
	if files != 1 {
		t.Fatalf("expected exactly 1 valid blob file counted, got %d", files)
	}
	if bytes != int64(len(blobData)) {
		t.Fatalf("expected %d bytes counted, got %d", len(blobData), bytes)
	}
}

func TestCollectorSnapshotCacheTTL(t *testing.T) {
	ctx := context.Background()
	callCount := 0
	currentTime := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	c := &Collector{
		C: Config{
			TTL: 2 * time.Second,
			Now: func() time.Time { return currentTime },
			Disk: func(dir string) (uint64, uint64, error) {
				callCount++
				return 500 << 20, 1000 << 20, nil
			},
		},
	}

	// 1. Initial snapshot call
	s1 := c.Snapshot(ctx)
	if s1 == nil {
		t.Fatal("expected non-nil snapshot")
	}
	if callCount == 0 {
		t.Error("expected disk collector to be called")
	}
	initialCalls := callCount

	// 2. Call again 1 second later (within 2s TTL)
	currentTime = currentTime.Add(1 * time.Second)
	s2 := c.Snapshot(ctx)
	if s1 != s2 {
		t.Errorf("expected cached snapshot pointer within TTL")
	}
	if callCount != initialCalls {
		t.Errorf("expected no additional disk calls within TTL, calls: %d", callCount)
	}

	// 3. Call 3 seconds later (exceeds 2s TTL)
	currentTime = currentTime.Add(3 * time.Second)
	s3 := c.Snapshot(ctx)
	if s3 == nil {
		t.Fatal("expected non-nil snapshot after TTL expiry")
	}
	if callCount <= initialCalls {
		t.Errorf("expected fresh collection after TTL expiry, calls: %d", callCount)
	}
}
