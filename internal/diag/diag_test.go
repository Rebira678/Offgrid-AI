package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"offgrid/internal/doctor"
)

func TestDiagBuildEmptyAndNilInputs(t *testing.T) {
	ctx := context.Background()
	zipBytes, err := Build(ctx, Inputs{})
	if err != nil {
		t.Fatalf("Build failed on empty inputs: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("expected 2 files in zip, got %d", len(zr.File))
	}

	var report Report
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("failed to open %s: %v", f.Name, err)
		}
		data := make([]byte, f.UncompressedSize64)
		_, _ = rc.Read(data)
		rc.Close()

		if f.Name == "report.json" {
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatalf("report.json is invalid json: %v", err)
			}
		}
	}

	if report.OS == "" || report.Arch == "" {
		t.Errorf("expected OS/Arch to be populated, got %s/%s", report.OS, report.Arch)
	}
	if report.Store != nil {
		t.Errorf("expected nil store diag, got %+v", report.Store)
	}
}

func TestDiagScrubbingAndErrorHandling(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "sub", "test.db")
	_ = os.MkdirAll(filepath.Dir(dbPath), 0o700)
	_ = os.WriteFile(dbPath, []byte("stub"), 0o600)

	home, _ := os.UserHomeDir()
	doctorFindings := []doctor.Check{
		{
			Name:   "storage permission",
			Status: "warn",
			Detail: "Path in " + filepath.Dir(dbPath) + " and home " + home + "/something",
			Fix:    "Inspect " + filepath.Dir(dbPath),
		},
	}

	hooksFile := filepath.Join(tmp, "hooks.json")
	_ = os.WriteFile(hooksFile, []byte(`{"hooks":[{"events":["task.created"],"include_text":true}]}`), 0o600)

	inputs := Inputs{
		Version:   "test-version",
		DBPath:    dbPath,
		StoreErr:  errors.New("store failed to open at " + dbPath),
		Doctor:    doctorFindings,
		Env:       []string{"OFFGRID_NODE=alpha", "OFFGRID_SECRET=supersecret", "OTHER_VAR=ignore"},
		HooksPath: hooksFile,
		Now:       time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
	}

	zipBytes, err := Build(ctx, inputs)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}

	var reportJSON string
	for _, f := range zr.File {
		if f.Name == "report.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(rc)
			rc.Close()
			reportJSON = buf.String()
		}
	}

	if strings.Contains(reportJSON, filepath.Dir(dbPath)) {
		t.Errorf("data dir was not scrubbed from report: %s", reportJSON)
	}
	if !strings.Contains(reportJSON, "\\u003cdata\\u003e") && !strings.Contains(reportJSON, "<data>") {
		t.Errorf("expected <data> placeholder in report: %s", reportJSON)
	}
	if strings.Contains(reportJSON, "supersecret") {
		t.Errorf("environment variable value leaked into report: %s", reportJSON)
	}
	if !strings.Contains(reportJSON, "OFFGRID_NODE") || !strings.Contains(reportJSON, "OFFGRID_SECRET") {
		t.Errorf("expected OFFGRID_ variable names in report: %s", reportJSON)
	}
	if strings.Contains(reportJSON, "OTHER_VAR") {
		t.Errorf("non-OFFGRID variable leaked into report: %s", reportJSON)
	}
}

func TestDescribeHooksEdges(t *testing.T) {
	// 1. Missing file
	if h := describeHooks(filepath.Join(t.TempDir(), "nonexistent.json")); h != nil {
		t.Errorf("expected nil for nonexistent file, got %+v", h)
	}

	// 2. Corrupted JSON file
	badFile := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(badFile, []byte("not-json"), 0o600)
	h := describeHooks(badFile)
	if h == nil || h.EventTypes["unreadable"] != 1 {
		t.Errorf("expected unreadable marker for bad json, got %+v", h)
	}

	// 3. Empty events list maps to 'all'
	allFile := filepath.Join(t.TempDir(), "all.json")
	_ = os.WriteFile(allFile, []byte(`{"hooks":[{"events":[]}]}`), 0o600)
	h = describeHooks(allFile)
	if h == nil || h.EventTypes["all"] != 1 {
		t.Errorf("expected 'all' mapping for empty events, got %+v", h)
	}
}
