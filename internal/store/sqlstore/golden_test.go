package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// One golden database per schema version we have ever shipped, forever. Each holds the same five ops written in
// that version's own table layout (the op that is the same, the shape that is different), so opening any of them
// with today's program must give the same task view, hash for hash. A new migration adds a new golden file and
// the test below refuses to pass without it.
//
// Honest limit: these were built from the migration list by buildOld, not by the programs that originally wrote
// them (the one real historical file is day30-golden.sqlite, schema 4, from the Day 30 binary). They prove that
// each table layout upgrades without loss; they cannot prove what an old program put in its data that the
// migration list does not describe.

func goldenPath(v int) string {
	return filepath.Join("testdata", "golden", fmt.Sprintf("v%d.sqlite", v))
}

type goldenFile struct {
	About     string   `json:"about"`
	Node      string   `json:"node"`
	Ops       int      `json:"ops"`
	StateHash string   `json:"state_hash"`
	Titles    []string `json:"titles"`
}

var goldenOps = []struct {
	kind, payload string
	ts            time.Duration
}{
	{"task.created", `{"id":"T1","title":"Replace pump seal","site":"north","priority":"high"}`, 0},
	{"task.created", `{"id":"T2","title":"Order filters","site":"","priority":"medium"}`, time.Minute},
	{"task.updated", `{"id":"T1","status":"in_progress"}`, 2 * time.Minute},
	{"task.note_added", `{"id":"T1","text":"waiting on parts"}`, 3 * time.Minute},
	{"task.updated", `{"id":"T2","status":"done"}`, 4 * time.Minute},
}

// buildOld writes a database as the program at schema version v would have left it: the migrations up to v, then
// the five ops, and from v4 on their hash chain.
func buildOld(t testing.TB, path string, v int) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open(driverName, dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if err := migrate(ctx, db, migrations[:v]); err != nil {
		t.Fatal(err)
	}
	if v >= 2 {
		if err := setMeta(ctx, db, "node_id", "golden"); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	for i, o := range goldenOps {
		ts := base.Add(o.ts).UnixNano()
		if v >= 3 {
			_, err = db.ExecContext(ctx, `INSERT INTO ops (node_id, seq, ts, counter, kind, payload) VALUES ('golden', ?, ?, 0, ?, ?)`, i+1, ts, o.kind, o.payload)
		} else {
			_, err = db.ExecContext(ctx, `INSERT INTO ops (node_id, seq, ts, kind, payload) VALUES ('golden', ?, ?, ?, ?)`, i+1, ts, o.kind, o.payload)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if v >= 4 {
		ops, err := loadMissingChain(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range ops {
			if _, err := chainAppend(ctx, db, op); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
}

// TestWriteGoldens regenerates golden files. It does nothing unless UPDATE_GOLDEN names a version (or "all").
// Existing files are never overwritten: a golden file's value is that it does not change.
func TestWriteGoldens(t *testing.T) {
	which := os.Getenv("UPDATE_GOLDEN")
	if which == "" {
		t.Skip("set UPDATE_GOLDEN=<version>|all to write missing golden files")
	}
	latest := migrations[len(migrations)-1].Version
	for v := 1; v <= latest; v++ {
		if which != "all" && which != strconv.Itoa(v) {
			continue
		}
		p := goldenPath(v)
		if _, err := os.Stat(p); err == nil {
			t.Logf("v%d exists, left alone", v)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		buildOld(t, p, v)
		os.Remove(p + "-wal")
		os.Remove(p + "-shm")
		t.Logf("wrote %s", p)
	}
	// the expected result, from a copy opened by today's program (written once)
	side := filepath.Join("testdata", "golden", "golden.json")
	if _, err := os.Stat(side); err != nil {
		tmp := newDB(t)
		buildOld(t, tmp, latest)
		s, err := Open(context.Background(), tmp, Options{NodeID: "golden", SkipUpgradeBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		h, _ := s.StateHash(context.Background())
		g := goldenFile{About: "What every golden database must become when opened by today's program. Never edit: if a change makes this hash differ, the change loses or alters user data.",
			Node: "golden", Ops: len(goldenOps), StateHash: h, Titles: []string{"Order filters", "Replace pump seal"}}
		j, _ := json.MarshalIndent(g, "", "  ")
		os.WriteFile(side, append(j, '\n'), 0o644)
	}
}

func readGolden(t *testing.T) goldenFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "golden", "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g goldenFile
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestEveryGoldenDatabaseUpgradesToTheSameStateWithNothingLost(t *testing.T) {
	ctx := context.Background()
	g := readGolden(t)
	latest := migrations[len(migrations)-1].Version
	for v := 1; v <= latest; v++ {
		raw, err := os.ReadFile(goldenPath(v))
		if err != nil {
			t.Fatalf("v%d: %v", v, err)
		}
		p := filepath.Join(t.TempDir(), "offgrid.db")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		var from int
		s, err := Open(ctx, p, Options{MustExist: true, NodeID: g.Node, OnUpgrade: func(f, _ int, _ string) { from = f }})
		if err != nil {
			t.Fatalf("v%d: open: %v", v, err)
		}
		if sv, _ := schemaVersion(ctx, s.db); sv != latest {
			t.Errorf("v%d: upgraded to %d, want %d", v, sv, latest)
		}
		if v < latest && (from != v || s.UpgradeBackup() == "") {
			t.Errorf("v%d: no safety copy (from=%d)", v, from)
		}
		if v == latest && s.UpgradeBackup() != "" {
			t.Errorf("v%d: a safety copy for a database that needed no upgrade", v)
		}
		if h, _ := s.StateHash(ctx); h != g.StateHash {
			t.Errorf("v%d: the task view hashes to %s, want %s: the upgrade changed what users see", v, h, g.StateHash)
		}
		if info, _ := s.Info(ctx); info.Ops != g.Ops {
			t.Errorf("v%d: %d ops, want %d", v, info.Ops, g.Ops)
		}
		if _, err := s.Verify(ctx); err != nil {
			t.Errorf("v%d: verify: %v", v, err)
		}
		if rep, err := s.VerifyChain(ctx); err != nil {
			t.Errorf("v%d: chain: %v", v, err)
		} else if v < 4 && rep.Retro != g.Ops {
			t.Errorf("v%d: %d ops chained after the fact, want %d", v, rep.Retro, g.Ops)
		}
		if drift, err := s.CheckSummary(ctx); err != nil || len(drift) != 0 {
			t.Errorf("v%d: summary %v %v", v, drift, err)
		}
		// it still works: a new write lands, and the log stays gapless and verifiable
		if _, err := s.AddNote(ctx, "T1", "after the upgrade"); err != nil {
			t.Errorf("v%d: write: %v", v, err)
		}
		if _, err := s.Verify(ctx); err != nil {
			t.Errorf("v%d: verify after a write: %v", v, err)
		}
		s.Close()
	}
}

func TestTheRealDay30DatabaseIsBackedUpBeforeItMigrates(t *testing.T) {
	ctx := context.Background()
	p, g := copyGolden(t)
	s, err := Open(ctx, p, Options{MustExist: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dir := s.UpgradeBackup()
	if dir == "" {
		t.Fatal("no safety copy of a schema 4 database")
	}
	m, err := VerifyBackup(ctx, dir)
	if err != nil || m.SchemaVersion != 4 || m.Ops != g.Ops {
		t.Fatalf("%v %+v", err, m)
	}
	if h := hashOf(t, s); h != g.StateHash {
		t.Fatal("the view changed")
	}
}
