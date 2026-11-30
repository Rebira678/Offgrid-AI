package sqlstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"offgrid/internal/task"
)

// bigStore makes a node with tasks, notes and two photos.
func bigStore(t *testing.T) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	s, clk := freshStore(t)
	for _, title := range []string{"Leaking pump", "Replace filter", "Check generator"} {
		clk.tick(time.Minute)
		tk := mk(t, s, title)
		if _, err := s.AddNote(ctx, tk.ID, "note on "+title); err != nil {
			t.Fatal(err)
		}
		if title == "Leaking pump" {
			attach(t, s, tk.ID, jpeg(5000, 1), "image/jpeg", "pump.jpg")
			attach(t, s, tk.ID, jpeg(7000, 2), "image/jpeg", "pump2.jpg")
		}
	}
	return s, filepath.Join(t.TempDir(), "backups", "b1")
}

func pumpID(t *testing.T, s *Store) string {
	t.Helper()
	ts, err := s.List(context.Background(), task.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range ts {
		if tk.Title == "Leaking pump" {
			return tk.ID
		}
	}
	t.Fatal("no pump task")
	return ""
}

func TestBackupIsWholeVerifiedAndMatchesTheLiveState(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	want, _ := s.StateHash(ctx)
	m, err := s.Backup(ctx, dest, BackupOptions{Blobs: true, Deep: true, Reason: "manual", Program: "9.9"})
	if err != nil {
		t.Fatal(err)
	}
	if m.StateHash != want || m.Ops != opCount(t, s) || m.SchemaVersion != 8 || m.Node != "node-a" || !m.Replayed || m.Reason != "manual" || m.Program != "9.9" ||
		!m.Blobs.Included || m.Blobs.Count != 2 || m.Blobs.Bytes != 12000 || len(m.Blobs.Damaged) != 0 || m.DBSHA256 == "" || m.Created.IsZero() {
		t.Fatalf("%+v", m)
	}
	for _, f := range []string{"offgrid.db", "manifest.json"} {
		fi, err := os.Stat(filepath.Join(dest, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, fi, err)
		}
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %o", fi.Mode().Perm())
	}
	if _, err := os.Stat(dest + ".partial"); !os.IsNotExist(err) {
		t.Fatal("a .partial folder was left")
	}
	got, err := VerifyBackup(ctx, dest)
	if err != nil || got.StateHash != want {
		t.Fatalf("%v %+v", err, got)
	}
	// a second backup to the same place is refused, and changes nothing
	if _, err := s.Backup(ctx, dest, BackupOptions{}); err == nil || !strings.Contains(err.Error(), "never overwrites") {
		t.Fatalf("%v", err)
	}
	if _, err := VerifyBackup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	// the backup without blobs says so
	m2, err := s.Backup(ctx, dest+"-noblobs", BackupOptions{})
	if err != nil || m2.Blobs.Included || m2.Replayed {
		t.Fatalf("%v %+v", err, m2)
	}
	if _, err := os.Stat(filepath.Join(dest+"-noblobs", "blobs")); !os.IsNotExist(err) {
		t.Fatal("blobs copied when not asked for")
	}
}

func TestABackupTakenWhileWritesContinueStillVerifies(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			s.Create(ctx, task.NewTask{Title: "busy " + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676%26)), Priority: task.PriorityLow})
		}
	}()
	time.Sleep(50 * time.Millisecond)
	m, err := s.Backup(ctx, dest, BackupOptions{Deep: true})
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if m.Ops <= 6 {
		t.Fatalf("expected the writer to have added ops, got %d", m.Ops)
	}
}

func TestACancelledBackupLeavesNothingBehind(t *testing.T) {
	s, dest := bigStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Backup(ctx, dest, BackupOptions{Blobs: true}); err == nil {
		t.Fatal("a cancelled backup succeeded")
	}
	for _, p := range []string{dest, dest + ".partial"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s was left behind", p)
		}
	}
}

func TestAStalePartialFolderIsReplacedAndCanBeSwept(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	os.MkdirAll(dest+".partial", 0o700)
	os.WriteFile(filepath.Join(dest+".partial", "junk"), []byte("x"), 0o600)
	if _, err := s.Backup(ctx, dest, BackupOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "junk")); err == nil {
		t.Fatal("junk from a crashed backup ended up in the new one")
	}
	os.MkdirAll(dest+"-2.partial", 0o700)
	os.MkdirAll(filepath.Join(filepath.Dir(dest), "keep"), 0o700)
	n, err := SweepPartialBackups(filepath.Dir(dest))
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "keep")); err != nil {
		t.Fatal("swept something that was not partial")
	}
	if n, err := SweepPartialBackups(filepath.Join(t.TempDir(), "nope")); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
}

func TestADamagedBlobIsLeftOutAndNamed(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	atts, _ := s.Attachments(ctx, pumpID(t, s))
	bad := atts[0].Hash
	p := filepath.Join(s.blobDir, bad[:2], bad[2:])
	b, _ := os.ReadFile(p)
	b[100] ^= 0xFF
	os.WriteFile(p, b, 0o600)
	m, err := s.Backup(ctx, dest, BackupOptions{Blobs: true})
	if err != nil {
		t.Fatal(err)
	}
	if m.Blobs.Count != 1 || len(m.Blobs.Damaged) != 1 || m.Blobs.Damaged[0] != bad {
		t.Fatalf("%+v", m.Blobs)
	}
	if _, err := VerifyBackup(ctx, dest); err != nil {
		t.Fatalf("the backup itself is sound: %v", err)
	}
}

func TestVerifyBackupCatchesEveryKindOfDamage(t *testing.T) {
	ctx := context.Background()
	s, _ := bigStore(t)
	root := t.TempDir()
	n := 0
	fresh := func() string {
		n++
		d := filepath.Join(root, "b", string(rune('a'+n)))
		if _, err := s.Backup(ctx, d, BackupOptions{Blobs: true}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	edit := func(d string, f func(m *BackupManifest)) {
		m, _ := ReadBackupManifest(d)
		f(&m)
		j, _ := json.Marshal(m)
		os.WriteFile(filepath.Join(d, "manifest.json"), j, 0o600)
	}
	firstBlob := func(d string) string {
		var p string
		walkBlobs(filepath.Join(d, "blobs"), func(h, path string, _ int64) error { p = path; return nil })
		return p
	}
	for name, c := range map[string]struct {
		mutate func(d string)
		want   string
	}{
		"database byte flipped": {func(d string) {
			p := filepath.Join(d, "offgrid.db")
			b, _ := os.ReadFile(p)
			b[len(b)/2] ^= 1
			os.WriteFile(p, b, 0o600)
		}, "does not match its manifest"},
		"database truncated": {func(d string) { os.Truncate(filepath.Join(d, "offgrid.db"), 4096) }, "does not match its manifest"},
		"database missing":   {func(d string) { os.Remove(filepath.Join(d, "offgrid.db")) }, "unreadable"},
		"manifest missing":   {func(d string) { os.Remove(filepath.Join(d, "manifest.json")) }, "not a backup folder"},
		"manifest garbage":   {func(d string) { os.WriteFile(filepath.Join(d, "manifest.json"), []byte("{"), 0o600) }, "damaged"},
		"newer format":       {func(d string) { edit(d, func(m *BackupManifest) { m.Format = 2 }) }, "format 2"},
		"wrong ops count":    {func(d string) { edit(d, func(m *BackupManifest) { m.Ops++ }) }, "manifest says"},
		"wrong schema":       {func(d string) { edit(d, func(m *BackupManifest) { m.SchemaVersion-- }) }, "manifest says"},
		"wrong state hash":   {func(d string) { edit(d, func(m *BackupManifest) { m.StateHash = strings.Repeat("0", 64) }) }, "task view hashes"},
		"blob changed": {func(d string) {
			p := firstBlob(d)
			b, _ := os.ReadFile(p)
			b[50] ^= 1
			os.WriteFile(p, b, 0o600)
		}, "do not match its name"},
		"blob removed":    {func(d string) { os.Remove(firstBlob(d)) }, "manifest says"},
		"blob count lies": {func(d string) { edit(d, func(m *BackupManifest) { m.Blobs.Count++ }) }, "manifest says"},
		"blob bytes lie":  {func(d string) { edit(d, func(m *BackupManifest) { m.Blobs.Bytes++ }) }, "manifest says"},
	} {
		d := fresh()
		c.mutate(d)
		if _, err := VerifyBackup(ctx, d); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v (want %q)", name, err, c.want)
		}
	}
	if _, err := VerifyBackup(ctx, fresh()); err != nil {
		t.Fatalf("an untouched backup: %v", err)
	}
	// a file that is not an Offgrid database at all
	d := fresh()
	os.Remove(filepath.Join(d, "offgrid.db"))
	os.WriteFile(filepath.Join(d, "offgrid.db"), []byte(strings.Repeat("not sqlite ", 500)), 0o600)
	sum, size, _ := hashFile(filepath.Join(d, "offgrid.db"))
	edit(d, func(m *BackupManifest) { m.DBBytes, m.DBSHA256 = size, sum })
	if _, err := VerifyBackup(ctx, d); err == nil {
		t.Fatal("a text file passed as a database")
	}
}

// ---- restore

func TestRestoreReproducesTheStateHashAndTheBlobs(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	want, _ := s.StateHash(ctx)
	if _, err := s.Backup(ctx, dest, BackupOptions{Blobs: true}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "new", "offgrid.db")
	rep, err := Restore(ctx, dest, target, RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.StateHashChecked || rep.KeptAt != "" || rep.BlobsRestored != 2 || rep.Replicas != 1 || rep.Manifest.StateHash != want {
		t.Fatalf("%+v", rep)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	r, err := Open(ctx, target, Options{MustExist: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if h, _ := r.StateHash(ctx); h != want {
		t.Fatalf("%s != %s", h, want)
	}
	atts, _ := r.Attachments(ctx, pumpID(t, r))
	if len(atts) != 2 || !atts[0].Present || !atts[1].Present {
		t.Fatalf("%+v", atts)
	}
	if _, err := r.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{target + ".restoring"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left", p)
		}
	}
}

func TestRestoreOverAnExistingDatabaseNeedsForceAndKeepsTheOldOne(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	if _, err := s.Backup(ctx, dest, BackupOptions{Blobs: true}); err != nil {
		t.Fatal(err)
	}
	oldHash, _ := s.StateHash(ctx)
	// the live database moves on after the backup
	mk(t, s, "made after the backup")
	moved, _ := s.StateHash(ctx)
	if moved == oldHash {
		t.Fatal("setup")
	}
	path := s.dbPath
	s.Close()

	if _, err := Restore(ctx, dest, path, RestoreOptions{}); !errors.Is(err, ErrRestoreExists) {
		t.Fatalf("%v", err)
	}
	chk, _ := Open(ctx, path, Options{MustExist: true})
	if h, _ := chk.StateHash(ctx); h != moved {
		t.Fatal("a refused restore changed the database")
	}
	chk.Close()

	rep, err := Restore(ctx, dest, path, RestoreOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.BlobsRestored != 0 {
		t.Fatalf("attachment files already there were copied again: %d", rep.BlobsRestored)
	}
	if rep.KeptAt == "" || !strings.HasPrefix(rep.KeptAt, path+".before-restore-") {
		t.Fatalf("%+v", rep)
	}
	now, _ := Open(ctx, path, Options{MustExist: true})
	defer now.Close()
	if h, _ := now.StateHash(ctx); h != oldHash {
		t.Fatalf("restored %s, want the backup's %s", h, oldHash)
	}
	kept, err := Open(ctx, filepath.Join(rep.KeptAt, filepath.Base(path)), Options{MustExist: true, SkipUpgradeBackup: true})
	if err != nil {
		t.Fatalf("the replaced database must still open: %v", err)
	}
	defer kept.Close()
	if h, _ := kept.StateHash(ctx); h != moved {
		t.Fatal("the kept database lost its newer change")
	}
}

func TestRestoreRefusesADatabaseAnotherProcessHolds(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	if _, err := s.Backup(ctx, dest, BackupOptions{}); err != nil {
		t.Fatal(err)
	}
	path := s.dbPath
	hold, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	tx, err := hold.BeginTx(ctx, nil) // takes the write lock (the project's dsn uses BEGIN IMMEDIATE)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	before, _ := os.ReadFile(path)
	if _, err := Restore(ctx, dest, path, RestoreOptions{Force: true}); !errors.Is(err, ErrInUse) {
		t.Fatalf("%v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("the database changed")
	}
	if ents, _ := filepath.Glob(path + ".before-restore-*"); len(ents) != 0 {
		t.Fatalf("%v", ents)
	}
}

// rewrite changes a backup's database in place and fixes its manifest so it still passes VerifyBackup: the shape of
// a backup that is internally consistent but whose view disagrees with its log.
func rewrite(t *testing.T, dir string, sqlText string, fixHash bool, edit func(db *Store)) {
	t.Helper()
	p := filepath.Join(dir, "offgrid.db")
	raw, err := OpenDB(p)
	if err != nil {
		t.Fatal(err)
	}
	if sqlText != "" {
		// the append-only triggers protect the log; a view table is fair game
		if _, err := raw.Exec(sqlText); err != nil {
			t.Fatal(err)
		}
	}
	raw.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	raw.Close()
	os.Remove(p + "-wal")
	os.Remove(p + "-shm")
	fr, err := InspectFile(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := ReadBackupManifest(dir)
	m.DBSHA256, m.DBBytes, _ = hashFile(p)
	if fixHash {
		m.StateHash = fr.StateHash
	}
	j, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(dir, "manifest.json"), j, 0o600)
}

func TestARestoreThatDoesNotReplayPutsTheOldDatabaseBack(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	if _, err := s.Backup(ctx, dest, BackupOptions{}); err != nil {
		t.Fatal(err)
	}
	live, _ := s.StateHash(ctx)
	path := s.dbPath
	id := pumpID(t, s)
	s.Close()
	rewrite(t, dest, `UPDATE tasks SET title = 'Edited behind the log''s back' WHERE id = '`+id+`'`, true, nil)

	if _, err := VerifyBackup(ctx, dest); err != nil {
		t.Fatalf("the doctored backup is internally consistent: %v", err)
	}
	_, err := Restore(ctx, dest, path, RestoreOptions{Force: true})
	if err == nil || !strings.Contains(err.Error(), "does not verify") || !strings.Contains(err.Error(), "previous database was put back") {
		t.Fatalf("%v", err)
	}
	back, err := Open(ctx, path, Options{MustExist: true})
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	if h, _ := back.StateHash(ctx); h != live {
		t.Fatal("the original was not put back")
	}
	if g, _ := filepath.Glob(path + ".before-restore-*"); len(g) != 0 {
		t.Fatalf("the aside folder was left: %v", g)
	}
	// with no old database there is nothing to put back, and the bad file is removed
	fresh := filepath.Join(t.TempDir(), "x.db")
	if _, err := Restore(ctx, dest, fresh, RestoreOptions{}); err == nil || !strings.Contains(err.Error(), "restored file was removed") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("a database that does not verify was left in place")
	}
}

func TestRestoreRefusesABackupFromANewerProgramAndAnUnusableOne(t *testing.T) {
	ctx := context.Background()
	s, dest := bigStore(t)
	if _, err := s.Backup(ctx, dest, BackupOptions{}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "o.db")
	rewrite(t, dest, `INSERT INTO schema_migrations (version, name) VALUES (99, 'from the future')`, true, nil)
	m, _ := ReadBackupManifest(dest)
	m.SchemaVersion = 99
	j, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(dest, "manifest.json"), j, 0o600)
	if _, err := Restore(ctx, dest, target, RestoreOptions{}); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("something was written")
	}
	os.WriteFile(filepath.Join(dest, "offgrid.db"), []byte("x"), 0o600)
	if _, err := Restore(ctx, dest, target, RestoreOptions{}); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("%v", err)
	}
}

// ---- the safety copy before an upgrade

func TestAnUpgradeThatChangesTheSchemaIsPrecededByAVerifiedCopy(t *testing.T) {
	ctx := context.Background()
	for _, v := range []int{1, 3, 4, 7} {
		path := newDB(t)
		buildOld(t, path, v)
		var gotFrom, gotTo int
		var gotDir string
		s, err := Open(ctx, path, Options{NodeID: "golden", OnUpgrade: func(f, to int, d string) { gotFrom, gotTo, gotDir = f, to, d }})
		if err != nil {
			t.Fatalf("v%d: %v", v, err)
		}
		dir := s.UpgradeBackup()
		s.Close()
		if dir == "" || dir != gotDir || gotFrom != v || gotTo != 8 || !strings.HasPrefix(dir, path+".backups/pre-upgrade-v") {
			t.Fatalf("v%d: %q %q %d %d", v, dir, gotDir, gotFrom, gotTo)
		}
		m, err := VerifyBackup(ctx, dir)
		if err != nil {
			t.Fatalf("v%d: %v", v, err)
		}
		if m.SchemaVersion != v || m.Ops != 5 || m.Blobs.Included || !strings.HasPrefix(m.Reason, "pre-upgrade") {
			t.Fatalf("v%d: %+v", v, m)
		}
		// the copy is the OLD database: it opens (and would upgrade again) to the same state
		s2, err := Open(ctx, path, Options{MustExist: true})
		if err != nil {
			t.Fatal(err)
		}
		if s2.UpgradeBackup() != "" {
			t.Fatalf("v%d: a second open made another safety copy", v)
		}
		s2.Close()
	}
}

func TestNoSafetyCopyWhenThereIsNothingToLose(t *testing.T) {
	ctx := context.Background()
	// a brand new database
	p := newDB(t)
	s, err := Open(ctx, p, Options{NodeID: "n"})
	if err != nil || s.UpgradeBackup() != "" {
		t.Fatalf("%v %q", err, s.UpgradeBackup())
	}
	s.Close()
	// a database already at the latest schema
	s, _ = Open(ctx, p, Options{NodeID: "n"})
	s.Close()
	if _, err := os.Stat(p + ".backups"); !os.IsNotExist(err) {
		t.Fatal("a backups folder for a database that needed none")
	}
	// an old schema with no ops
	q := newDB(t)
	raw, _ := OpenDB(q)
	migrate(ctx, raw, migrations[:5])
	raw.Close()
	s, err = Open(ctx, q, Options{NodeID: "n"})
	if err != nil || s.UpgradeBackup() != "" {
		t.Fatalf("%v %q", err, s.UpgradeBackup())
	}
	s.Close()
	// the switch for scratch databases
	r := newDB(t)
	buildOld(t, r, 4)
	s, err = Open(ctx, r, Options{NodeID: "golden", SkipUpgradeBackup: true})
	if err != nil || s.UpgradeBackup() != "" {
		t.Fatalf("%v", err)
	}
	s.Close()
	if _, err := os.Stat(r + ".backups"); !os.IsNotExist(err) {
		t.Fatal("SkipUpgradeBackup made a copy")
	}
}

func TestIfTheSafetyCopyCannotBeMadeTheUpgradeDoesNotHappen(t *testing.T) {
	ctx := context.Background()
	path := newDB(t)
	buildOld(t, path, 5)
	os.WriteFile(path+".backups", []byte("a file where the folder should be"), 0o600) // mkdir will fail
	_, err := Open(ctx, path, Options{NodeID: "golden"})
	if err == nil || !strings.Contains(err.Error(), "not upgrading") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("%v", err)
	}
	raw, _ := OpenDB(path)
	defer raw.Close()
	if v, _ := schemaVersion(ctx, raw); v != 5 {
		t.Fatalf("the schema moved to %d anyway", v)
	}
	var n int
	raw.QueryRow(`SELECT COUNT(*) FROM ops`).Scan(&n)
	if n != 5 {
		t.Fatalf("%d ops", n)
	}
}

func TestEveryNewMigrationNeedsAGoldenDatabase(t *testing.T) {
	latest := migrations[len(migrations)-1].Version
	for v := 1; v <= latest; v++ {
		if _, err := os.Stat(goldenPath(v)); err != nil {
			t.Errorf("schema version %d has no golden database (%s). Run: UPDATE_GOLDEN=%d go test ./internal/store/sqlstore -run TestWriteGoldens", v, goldenPath(v), v)
		}
	}
	ents, _ := filepath.Glob(filepath.Join("testdata", "golden", "v*.sqlite"))
	if len(ents) != latest {
		t.Errorf("%d golden files for %d schema versions", len(ents), latest)
	}
}
