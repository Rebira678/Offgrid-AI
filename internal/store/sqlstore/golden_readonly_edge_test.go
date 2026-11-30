package sqlstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectGoldenDatabasesReadOnlyIntegrity(t *testing.T) {
	ctx := context.Background()
	latest := migrations[len(migrations)-1].Version
	tmp := t.TempDir()

	for v := 1; v <= latest; v++ {
		p := goldenPath(v)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing golden file for v%d: %v", v, err)
		}

		// Copy golden file to isolated temp path to inspect
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(tmp, filepath.Base(p))
		if err := os.WriteFile(target, data, 0o600); err != nil {
			t.Fatal(err)
		}

		// InspectFile should verify integrity read-only without errors
		fr, err := InspectFile(ctx, target)
		if err != nil {
			t.Fatalf("v%d: InspectFile failed: %v", v, err)
		}
		if fr.SchemaVersion != v {
			t.Errorf("v%d: InspectFile reported schema %d, want %d", v, fr.SchemaVersion, v)
		}
		if fr.Ops != len(goldenOps) {
			t.Errorf("v%d: InspectFile reported %d ops, want %d", v, fr.Ops, len(goldenOps))
		}
	}
}

func TestInspectNonDatabaseFileRejection(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Text file
	textFile := filepath.Join(tmp, "plain.txt")
	if err := os.WriteFile(textFile, []byte("plain text content, not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectFile(ctx, textFile); err == nil {
		t.Fatal("expected InspectFile to reject plain text file")
	}

	// 2. Empty file
	emptyFile := filepath.Join(tmp, "empty.db")
	if err := os.WriteFile(emptyFile, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectFile(ctx, emptyFile); err == nil {
		t.Fatal("expected InspectFile to reject empty file")
	}
}
