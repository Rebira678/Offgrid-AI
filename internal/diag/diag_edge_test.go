package diag

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"offgrid/internal/doctor"
)

func TestDiagNonExistentAndDirectoryFiles(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	testFile := filepath.Join(tmpDir, "exists.key")
	if err := os.WriteFile(testFile, []byte("fake-key-data-12345"), 0600); err != nil {
		t.Fatal(err)
	}

	nonExistentFile := filepath.Join(tmpDir, "missing.key")
	subDir := filepath.Join(tmpDir, "some-folder")
	if err := os.Mkdir(subDir, 0700); err != nil {
		t.Fatal(err)
	}

	zipBytes, err := Build(ctx, Inputs{
		Files: []string{testFile, nonExistentFile, subDir},
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	report, err := extractReport(zipBytes)
	if err != nil {
		t.Fatalf("failed extracting report: %v", err)
	}

	if len(report.Files) != 3 {
		t.Fatalf("expected 3 file reports, got %d", len(report.Files))
	}

	// 1. Existing file
	f0 := report.Files[0]
	if f0.Name != "exists.key" || !f0.Exists || f0.Bytes != int64(len("fake-key-data-12345")) {
		t.Errorf("unexpected file 0: %+v", f0)
	}

	// 2. Missing file
	f1 := report.Files[1]
	if f1.Name != "missing.key" || f1.Exists || f1.Bytes != 0 || f1.Mode != "" {
		t.Errorf("unexpected file 1: %+v", f1)
	}

	// 3. Directory
	f2 := report.Files[2]
	if f2.Name != "some-folder" || !f2.Exists {
		t.Errorf("unexpected file 2: %+v", f2)
	}
}

func TestDiagScrubbingEmptyPathsAndRoot(t *testing.T) {
	// Ensure scrub() doesn't panic or corrupt text when dataDir or home are empty or "/"
	cases := []struct {
		in      string
		dataDir string
		home    string
		want    string
	}{
		{"normal text", "", "", "normal text"},
		{"/root/file", "", "", "/root/file"},
		{"/data/db.sqlite: corrupted", "/data", "/home/user", "<data>/db.sqlite: corrupted"},
		{"/home/user/.offgrid/key: locked", "/data", "/home/user", "~/.offgrid/key: locked"},
	}

	for _, tc := range cases {
		got := scrub(tc.in, tc.dataDir, tc.home)
		if got != tc.want {
			t.Errorf("scrub(%q, %q, %q) = %q, want %q", tc.in, tc.dataDir, tc.home, got, tc.want)
		}
	}
}

func TestDiagDoctorUnicodeAndStoreErrorScrubbing(t *testing.T) {
	ctx := context.Background()
	home, _ := os.UserHomeDir()

	in := Inputs{
		Version:  "1.2.3",
		Now:      time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
		StoreErr: errors.New("open " + home + "/secret/db.sqlite: permission denied"),
		Doctor: []doctor.Check{
			{
				Name:   "unicode_check_🚀",
				Level:  doctor.Warn,
				Status: doctor.Warn.String(),
				Detail: "File at " + home + "/path/has/unicode/✨/item.db",
				Fix:    "Delete " + home + "/path",
			},
		},
	}

	zipBytes, err := Build(ctx, in)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	report, err := extractReport(zipBytes)
	if err != nil {
		t.Fatalf("failed extracting report: %v", err)
	}

	if report.StoreError != "open ~/secret/db.sqlite: permission denied" {
		t.Errorf("StoreError scrub mismatch: %q", report.StoreError)
	}

	if len(report.Doctor) != 1 {
		t.Fatalf("expected 1 doctor check, got %d", len(report.Doctor))
	}
	if report.Doctor[0].Detail != "File at ~/path/has/unicode/✨/item.db" {
		t.Errorf("Doctor Detail scrub mismatch: %q", report.Doctor[0].Detail)
	}
	if report.Doctor[0].Fix != "Delete ~/path" {
		t.Errorf("Doctor Fix scrub mismatch: %q", report.Doctor[0].Fix)
	}
}

func TestDiagCorruptWebhookFileHandling(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	// 1. Non-existent webhook file
	zipBytes, err := Build(ctx, Inputs{
		HooksPath: filepath.Join(tmpDir, "missing_hooks.json"),
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	report, err := extractReport(zipBytes)
	if err != nil {
		t.Fatalf("extract report failed: %v", err)
	}
	if report.Webhooks != nil {
		t.Errorf("expected nil Webhooks for missing file, got %+v", report.Webhooks)
	}

	// 2. Corrupt JSON in webhook file
	corruptHooks := filepath.Join(tmpDir, "corrupt_hooks.json")
	if err := os.WriteFile(corruptHooks, []byte("{not valid json!"), 0644); err != nil {
		t.Fatal(err)
	}
	zipBytes, err = Build(ctx, Inputs{
		HooksPath: corruptHooks,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	report, err = extractReport(zipBytes)
	if err != nil {
		t.Fatalf("extract report failed: %v", err)
	}
	if report.Webhooks == nil || report.Webhooks.EventTypes["unreadable"] != 1 {
		t.Errorf("expected unreadable marker for corrupt JSON, got %+v", report.Webhooks)
	}
}
