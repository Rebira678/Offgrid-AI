package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"offgrid/internal/diag"
)

func TestDiagDefaultNamingAndFilePermissions(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(origDir)

	db := opsDB(t)

	// Run diag without -out in tmp working directory
	code, out, errOut := runCLI(t, "", "diag", "-db", db)
	if code != 0 {
		t.Fatalf("diag failed: %d, %s, %s", code, out, errOut)
	}

	match := regexp.MustCompile(`wrote (offgrid-diag-\S+\.zip)`).FindStringSubmatch(out)
	if len(match) < 2 {
		t.Fatalf("could not extract zip name from: %s", out)
	}
	zipName := match[1]

	// Verify file mode is 0600
	fi, err := os.Stat(filepath.Join(tmp, zipName))
	if err != nil {
		t.Fatalf("zip file stat failed: %v", err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Errorf("expected permissions 0600, got %o", fi.Mode().Perm())
	}

	// Verify zip contents
	zipBytes, err := os.ReadFile(filepath.Join(tmp, zipName))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}

	var report diag.Report
	for _, f := range zr.File {
		if f.Name == "report.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &report); err != nil {
				t.Fatalf("invalid report json: %v", err)
			}
		}
	}

	if report.Store == nil || report.Store.Ops == 0 {
		t.Errorf("expected Store stats in diag report, got %+v", report.Store)
	}
}

func TestDiagUnopenableStoreReportsSafely(t *testing.T) {
	tmp := t.TempDir()
	// Create a folder where the db file is supposed to be, making it impossible for SQLite to open as a file
	bogusDB := filepath.Join(tmp, "folder.db")
	if err := os.MkdirAll(bogusDB, 0755); err != nil {
		t.Fatal(err)
	}

	outZip := filepath.Join(tmp, "bundle.zip")
	code, out, errOut := runCLI(t, "", "diag", "-db", bogusDB, "-out", outZip)
	if code != 0 {
		t.Fatalf("diag should not crash on unopenable db: code %d, %s, %s", code, out, errOut)
	}

	zipBytes, err := os.ReadFile(outZip)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatal(err)
	}

	var report diag.Report
	for _, f := range zr.File {
		if f.Name == "report.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			_ = json.Unmarshal(b, &report)
		}
	}

	if report.Store != nil {
		t.Errorf("expected nil Store when DB cannot be opened")
	}
	if report.StoreError == "" {
		t.Errorf("expected non-empty StoreError in report")
	}
}
