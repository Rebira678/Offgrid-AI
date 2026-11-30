package sqlstore

import (
	"context"
	"os"
	"testing"
)

func TestUpgradeBackupRefusalWhenBackupsPathIsFile(t *testing.T) {
	ctx := context.Background()
	p, g := copyGolden(t)

	// Block the backups folder by creating a regular file at p + ".backups"
	blocker := p + ".backups"
	if err := os.WriteFile(blocker, []byte("blocking directory creation"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Attempting to open the golden schema 4 database must fail because pre-upgrade copy cannot be created
	_, err := Open(ctx, p, Options{MustExist: true})
	if err == nil {
		t.Fatal("expected Open to fail when upgrade safety copy cannot be created")
	}

	// Re-inspect the file directly to prove the schema was NOT changed
	fr, err := InspectFile(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if fr.SchemaVersion != 4 {
		t.Fatalf("database schema was mutated despite upgrade copy failure! got version %d, want 4", fr.SchemaVersion)
	}
	if fr.Ops != g.Ops {
		t.Fatalf("database ops were lost! got %d, want %d", fr.Ops, g.Ops)
	}
}
