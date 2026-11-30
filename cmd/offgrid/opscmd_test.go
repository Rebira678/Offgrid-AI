package main

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"offgrid/internal/store/sqlstore"
	"offgrid/internal/task"
)

func opsDB(t *testing.T) string {
	t.Helper()
	db := filepath.Join(t.TempDir(), "node", "offgrid.db")
	os.MkdirAll(filepath.Dir(db), 0o700)
	if code, out, e := runCLI(t, "", "exec", "-db", db, `{"intent":"create_task","title":"Leaking pump","site":"4","priority":"high"}`, `{"intent":"create_task","title":"Replace filter"}`); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	return db
}

func TestBackupCreateVerifyListRestoreRoundTrip(t *testing.T) {
	db := opsDB(t)
	code, out, e := runCLI(t, "", "backup", "create", "-db", db)
	if code != 0 || !strings.Contains(out, "full replay of the log") || !strings.Contains(out, "state hash ") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	dir := regexp.MustCompile(`backup (\S+)\n`).FindStringSubmatch(out)[1]
	if !strings.HasPrefix(dir, db+".backups/backup-") {
		t.Fatal(dir)
	}
	if code, out, _ := runCLI(t, "", "backup", "verify", dir); code != 0 || !strings.Contains(out, "ok: ") {
		t.Fatal(code, out)
	}
	if code, out, _ := runCLI(t, "", "backup", "list", "-db", db); code != 0 || !strings.Contains(out, "backup-") || !strings.Contains(out, "2 ops") {
		t.Fatal(code, out)
	}
	// change the live database, then restore: the later change is gone and the old file is kept
	runCLI(t, "", "exec", "-db", db, `{"intent":"create_task","title":"After the backup"}`)
	if code, _, e := runCLI(t, "", "backup", "restore", "-from", dir, "-db", db); code != 1 || !strings.Contains(e, "-force") {
		t.Fatalf("%d %s", code, e)
	}
	code, out, e = runCLI(t, "", "backup", "restore", "-from", dir, "-db", db, "-force")
	if code != 0 || !strings.Contains(out, "exactly the backup's hash") || !strings.Contains(out, "is kept in") || strings.Contains(out, "IMPORTANT") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	_, list, _ := runCLI(t, "", "exec", "-db", db, `{"intent":"list_tasks"}`)
	if !strings.Contains(list, "Leaking pump") || strings.Contains(list, "After the backup") {
		t.Fatal(list)
	}
	// damage: verify says NOT USABLE and exits 1, restore refuses without touching anything
	os.WriteFile(filepath.Join(dir, "offgrid.db"), []byte("damaged"), 0o600)
	if code, _, e := runCLI(t, "", "backup", "verify", dir); code != 1 || !strings.Contains(e, "NOT USABLE") {
		t.Fatal(code, e)
	}
	if code, _, e := runCLI(t, "", "backup", "restore", "-from", dir, "-db", db, "-force"); code != 1 || !strings.Contains(e, "nothing was changed") {
		t.Fatal(code, e)
	}
	// usage
	for _, args := range [][]string{{"backup", "verify"}, {"backup", "restore"}, {"backup", "create"}, {"backup", "nope"}, {"backup", "create", "-db", db, "-keep", "-1"}} {
		if code, _, _ := runCLI(t, "", args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	if code, _, _ := runCLI(t, "", "backup", "create", "-db", filepath.Join(t.TempDir(), "none.db")); code == 0 {
		t.Fatal("a backup of a database that does not exist")
	}
	if code, out, _ := runCLI(t, "", "backup", "list", "-db", filepath.Join(t.TempDir(), "x.db")); code != 0 || !strings.Contains(out, "no backups") {
		t.Fatal(code, out)
	}
	if code, out, _ := runCLI(t, "", "backup"); code != 0 || !strings.Contains(out, "backup create") {
		t.Fatal(out)
	}
}

func TestBackupOutIsNeverOverwrittenAndQuickSkipsTheReplay(t *testing.T) {
	db := opsDB(t)
	out := filepath.Join(t.TempDir(), "mine")
	code, so, _ := runCLI(t, "", "backup", "create", "-db", db, "-out", out, "-quick", "-blobs=false")
	if code != 0 || strings.Contains(so, "replay") || strings.Contains(so, "attachment") {
		t.Fatalf("%d %s", code, so)
	}
	if code, _, e := runCLI(t, "", "backup", "create", "-db", db, "-out", out); code != 1 || !strings.Contains(e, "never overwrites") || !strings.Contains(e, "No backup was made") {
		t.Fatal(code, e)
	}
}

func TestBackupKeepPrunesOldBackupsButNeverTheUpgradeCopiesOrStrangers(t *testing.T) {
	db := opsDB(t)
	bd := backupsDir(db)
	os.MkdirAll(bd, 0o700)
	mkOld := func(name string, manifest bool) {
		os.MkdirAll(filepath.Join(bd, name), 0o700)
		if manifest {
			os.WriteFile(filepath.Join(bd, name, "manifest.json"), []byte("{}"), 0o600)
		}
	}
	mkOld("backup-20200101T000000Z", true)
	mkOld("backup-20200102T000000Z", true)
	mkOld("backup-20200103T000000Z", true)
	mkOld("pre-upgrade-v4-to-v8-20200101T000000Z", true)
	mkOld("backup-notes-no-manifest", false)
	mkOld("something-else", true)
	code, out, e := runCLI(t, "", "backup", "create", "-db", db, "-keep", "2", "-quick")
	if code != 0 || !strings.Contains(out, "removed 2 older backup(s), keeping 2") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	ents, _ := os.ReadDir(bd)
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	joined := strings.Join(got, " ")
	for _, want := range []string{"backup-20200103T000000Z", "pre-upgrade-v4-to-v8-20200101T000000Z", "backup-notes-no-manifest", "something-else"} {
		if !strings.Contains(joined, want) {
			t.Errorf("%s was removed: %v", want, got)
		}
	}
	for _, gone := range []string{"backup-20200101T000000Z", "backup-20200102T000000Z"} {
		if strings.Contains(joined, gone) {
			t.Errorf("%s was kept: %v", gone, got)
		}
	}
	// -keep with an explicit -out does not prune: the person chose where it goes
	runCLI(t, "", "backup", "create", "-db", db, "-keep", "1", "-quick", "-out", filepath.Join(t.TempDir(), "elsewhere"))
	if ents2, _ := os.ReadDir(bd); len(ents2) != len(ents) {
		t.Fatal("-out pruned the default folder")
	}
}

func TestRestoreWarnsWhenOtherReplicasMayHoldNewerOps(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := sqlstore.Open(ctx, filepath.Join(dir, "a.db"), sqlstore.Options{NodeID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := sqlstore.Open(ctx, filepath.Join(dir, "b.db"), sqlstore.Options{NodeID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	a.Create(ctx, task.NewTask{Title: "from a", Priority: task.PriorityLow})
	b.Create(ctx, task.NewTask{Title: "from b", Priority: task.PriorityLow})
	ops, _ := b.Ops(ctx, 0, 100)
	if _, err := a.ApplyRemote(ctx, ops); err != nil {
		t.Fatal(err)
	}
	b.Close()
	bk := filepath.Join(dir, "bk")
	if _, err := a.Backup(ctx, bk, sqlstore.BackupOptions{}); err != nil {
		t.Fatal(err)
	}
	a.Close()
	code, out, e := runCLI(t, "", "backup", "restore", "-from", bk, "-db", filepath.Join(dir, "new.db"))
	if code != 0 || !strings.Contains(out, "IMPORTANT") || !strings.Contains(out, "2 replicas") || !strings.Contains(out, "BEFORE you add or change") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}

// ---- init

func TestInitBuildsANodeAndIsSafeToRunAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	var o, e bytes.Buffer
	if code := cmdInit([]string{"-dir", dir, "-label", "North site", "-profile", "light", "-yes", "-bin", "/opt/offgrid/offgrid", "-user", "svc"}, strings.NewReader(""), &o, &e); code != 0 {
		t.Fatalf("%d\n%s\n%s", code, o.String(), e.String())
	}
	for f, mode := range map[string]os.FileMode{"device.key": 0o600, "offgrid.db": 0o600, "offgrid.env": 0o600} {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != mode {
			t.Errorf("%s mode %o", f, fi.Mode().Perm())
		}
	}
	if fi, _ := os.Stat(dir); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %o", fi.Mode().Perm())
	}
	env, _ := os.ReadFile(filepath.Join(dir, "offgrid.env"))
	for _, want := range []string{"OFFGRID_DB=" + filepath.Join(dir, "offgrid.db"), "OFFGRID_IDENTITY_KEY=" + filepath.Join(dir, "device.key"), "OFFGRID_PROFILE=light"} {
		if !strings.Contains(string(env), want) {
			t.Errorf("env lacks %q:\n%s", want, env)
		}
	}
	unit, _ := os.ReadFile(filepath.Join(dir, "systemd", "offgrid-node.service"))
	for _, want := range []string{"User=svc", "EnvironmentFile=" + dir + "/offgrid.env", "ExecStart=/opt/offgrid/offgrid phone serve", "ReadWritePaths=" + dir, "NoNewPrivileges=true"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit lacks %q", want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "systemd", "offgrid-backup.service")); !strings.Contains(string(b), "backup create -db ${OFFGRID_DB} -keep 14") {
		t.Errorf("backup unit:\n%s", b)
	}
	if !strings.Contains(o.String(), "first admin") || !strings.Contains(o.String(), "Readiness checks") || !strings.Contains(o.String(), "Next:") {
		t.Errorf("%s", o.String())
	}

	// the node is real: it has one admin, this device
	st, err := openExistingStore(context.Background(), filepath.Join(dir, "offgrid.db"), sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rep, _ := st.Members(context.Background())
	st.Close()
	if len(rep.Members) != 1 || rep.Members[0].Role != sqlstore.RoleAdmin || rep.Members[0].Label != "North site" {
		t.Fatalf("%+v", rep.Members)
	}

	// run it again with different answers: nothing that exists changes
	snap := func() map[string]string {
		m := map[string]string{}
		filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && !strings.HasSuffix(p, "-wal") && !strings.HasSuffix(p, "-shm") {
				b, _ := os.ReadFile(p)
				m[p] = string(b)
			}
			return nil
		})
		return m
	}
	before := snap()
	o.Reset()
	e.Reset()
	if code := cmdInit([]string{"-dir", dir, "-label", "Someone else", "-profile", "full", "-yes", "-user", "other"}, strings.NewReader(""), &o, &e); code != 0 {
		t.Fatalf("%d %s %s", code, o.String(), e.String())
	}
	after := snap()
	for p, b := range before {
		if after[p] != b {
			t.Errorf("%s changed on the second run", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("files appeared: %d -> %d", len(before), len(after))
	}
	if !strings.Contains(o.String(), "kept the existing device key") || !strings.Contains(o.String(), "kept the existing database") || !strings.Contains(o.String(), "kept the existing") {
		t.Errorf("%s", o.String())
	}
}

func TestInitAsksWhenNotToldAndEnterTakesTheDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OFFGRID_HOME", filepath.Join(home, "default"))
	custom := filepath.Join(home, "asked")
	var o, e bytes.Buffer
	if code := cmdInit([]string{"-bin", "/x/offgrid"}, strings.NewReader(custom+"\nAna's laptop\n\n"), &o, &e); code != 0 {
		t.Fatalf("%d %s %s", code, o.String(), e.String())
	}
	if _, err := os.Stat(filepath.Join(custom, "offgrid.db")); err != nil {
		t.Fatal("did not use the folder it was told")
	}
	if _, err := os.Stat(filepath.Join(home, "default")); err == nil {
		t.Fatal("made the default folder too")
	}
	if b, _ := os.ReadFile(filepath.Join(custom, "offgrid.env")); !strings.Contains(string(b), "OFFGRID_PROFILE=full") {
		t.Fatalf("Enter did not take the default profile:\n%s", b)
	}
	if !strings.Contains(o.String(), "Where should this node keep its data? [") {
		t.Fatal(o.String())
	}
	// EOF on stdin: all defaults, no hang
	t.Setenv("OFFGRID_HOME", filepath.Join(home, "d2"))
	if code := cmdInit([]string{"-bin", "/x/offgrid"}, strings.NewReader(""), &o, &e); code != 0 {
		t.Fatalf("%d %s", code, e.String())
	}
	if _, err := os.Stat(filepath.Join(home, "d2", "offgrid.db")); err != nil {
		t.Fatal(err)
	}
}

func TestInitRefusals(t *testing.T) {
	var o, e bytes.Buffer
	if code := cmdInit([]string{"-dir", t.TempDir(), "-yes", "-profile", "huge"}, strings.NewReader(""), &o, &e); code != 2 || !strings.Contains(e.String(), "full or light") {
		t.Fatalf("%d %s", code, e.String())
	}
	e.Reset()
	if code := cmdInit([]string{"-dir", filepath.Join(t.TempDir(), "has space"), "-yes"}, strings.NewReader(""), &o, &e); code != 2 || !strings.Contains(e.String(), "space") {
		t.Fatalf("%d %s", code, e.String())
	}
	e.Reset()
	if code := cmdInit([]string{"-dir", t.TempDir(), "-yes", "-user", "two words"}, strings.NewReader(""), &o, &e); code != 2 {
		t.Fatalf("%d", code)
	}
	// a damaged key is never replaced
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "device.key"), []byte("not a key"), 0o600)
	e.Reset()
	if code := cmdInit([]string{"-dir", dir, "-yes"}, strings.NewReader(""), &o, &e); code != 1 {
		t.Fatalf("%d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "device.key")); string(b) != "not a key" {
		t.Fatal("a key file that would not load was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "offgrid.db")); err == nil {
		t.Fatal("made a database with no usable key")
	}
	if code, out, _ := runCLI(t, "", "init", "help"); code != 0 || !strings.Contains(out, "never replaces anything") {
		t.Fatal(out)
	}
}

func TestTheGeneratedUnitsAreValidSystemd(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("no systemd-analyze")
	}
	dir := filepath.Join(t.TempDir(), "node")
	var o, e bytes.Buffer
	exe, _ := os.Executable()
	if code := cmdInit([]string{"-dir", dir, "-yes", "-bin", exe}, strings.NewReader(""), &o, &e); code != 0 {
		t.Fatal(e.String())
	}
	for _, u := range []string{"offgrid-node.service", "offgrid-backup.service", "offgrid-backup.timer"} {
		out, err := exec.Command("systemd-analyze", "verify", filepath.Join(dir, "systemd", u)).CombinedOutput()
		// verify also complains about things that are true only on a real host (the user, the cert files)
		// or warnings about unrelated host services in /usr/lib/systemd (e.g. on CI runners).
		for _, line := range strings.Split(string(out), "\n") {
			l := strings.ToLower(line)
			if line == "" || strings.Contains(l, "failed to") && (strings.Contains(l, "user") || strings.Contains(l, "bus") || strings.Contains(l, "connect")) ||
				strings.Contains(l, "user ") || strings.Contains(l, "not-found") || strings.Contains(l, "no such file") || strings.Contains(l, "executable") ||
				strings.Contains(l, "cpuaccounting") || strings.Contains(l, "/usr/lib/systemd") || strings.Contains(l, "/lib/systemd") ||
				!strings.Contains(line, u) {
				continue
			}
			t.Errorf("%s: %s (err %v)", u, line, err)
		}
	}
}

// ---- diag

func TestTheSupportBundleHasNoTaskTextAndNoSecrets(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "SECRETDIR-acme")
	os.MkdirAll(dir, 0o700)
	db := filepath.Join(dir, "offgrid.db")
	key := filepath.Join(dir, "device.key")
	t.Setenv("OFFGRID_IDENTITY_KEY", key)
	if code, _, e := runCLI(t, "", "identity", "init", "-key", key); code != 0 {
		t.Fatal(e)
	}
	keyBytes, _ := os.ReadFile(key)

	st, err := openStoreForTest(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Found(ctx, "MEMBERLABEL-Ana-Tesfaye"); err != nil {
		t.Fatal(err)
	}
	tk, _, _ := st.Create(ctx, task.NewTask{Title: "TITLEMARK pump at the clinic", Site: "SITEMARK-north-dam", Priority: task.PriorityHigh})
	st.AddNote(ctx, tk.ID, "NOTEMARK the gate code is 4411")
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}, bytes.Repeat([]byte{9}, 300)...)
	st.AddAttachment(ctx, tk.ID, bytes.NewReader(jpeg), int64(len(jpeg)), "image/jpeg", "ATTACHMARK-passport-scan.jpg")
	st.Close()

	sessionKey := filepath.Join(dir, "phone-session.key")
	os.WriteFile(sessionKey, []byte("SESSIONSECRET-0123456789abcdef0123456789abcdef"), 0o600)
	hooks := filepath.Join(dir, "webhooks.json")
	os.WriteFile(hooks, []byte(`{"hooks":[{"id":"wh_1","url":"https://hooks.example.com/services/URLTOKEN-abc123","secret":"HOOKSECRET-ffff","events":["task.created"],"include_text":true}],"cursor":3}`), 0o600)
	t.Setenv("OFFGRID_SYNC_KEY", "ENVVALUE-supersecret")
	t.Setenv("OFFGRID_HOST", "ENVNODE-value")

	out := filepath.Join(t.TempDir(), "bundle.zip")
	code, so, se := runCLI(t, "", "diag", "-db", db, "-out", out)
	if code != 0 || !strings.Contains(so, "wrote ") {
		t.Fatalf("%d %s %s", code, so, se)
	}
	if fi, _ := os.Stat(out); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("bundle mode %o", fi.Mode().Perm())
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	var all strings.Builder
	var report string
	for _, f := range zr.File {
		names = append(names, f.Name)
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		all.Write(b)
		if f.Name == "report.json" {
			report = string(b)
		}
	}
	if strings.Join(names, ",") != "README.txt,report.json" {
		t.Fatalf("%v", names)
	}
	text := all.String()
	for _, secret := range []string{
		"TITLEMARK", "SITEMARK", "NOTEMARK", "ATTACHMARK", "passport", "4411", "MEMBERLABEL", "Ana", "Tesfaye",
		"SESSIONSECRET", "HOOKSECRET", "URLTOKEN", "hooks.example.com", "ENVVALUE", "supersecret", "ENVNODE-value",
		"SECRETDIR", "acme", strings.TrimSpace(string(keyBytes)), dir,
	} {
		if strings.Contains(text, secret) {
			t.Errorf("the bundle contains %q", secret)
		}
	}
	for _, want := range []string{`"schema_version": 8`, `"attachments": 1`, `"notes": 1`, `"OFFGRID_SYNC_KEY"`, `"OFFGRID_HOST"`, `"hooks": 1`, `"hooks_that_send_text": 1`, `"task.created": 1`, `"state_hash"`, `"phone-session.key"`, `"admins": 1`, `"task.created": 1`} {
		if !strings.Contains(report, want) {
			t.Errorf("report.json lacks %s", want)
		}
	}
	if !regexp.MustCompile(`"ops": [1-9][0-9]*,`).MatchString(report) || strings.Count(report, `"name": "device.key"`) != 1 {
		t.Errorf("ops count missing, or a file listed twice:\n%s", report)
	}
	if !regexp.MustCompile(`"device": "dev_[0-9a-f]{8}…"`).MatchString(report) {
		t.Errorf("device IDs should be cut short:\n%s", report)
	}
	if strings.Contains(report, "dev_"+strings.Repeat("a", 0)) && regexp.MustCompile(`dev_[0-9a-f]{32}`).MatchString(report) {
		t.Error("a full device ID is in the bundle")
	}
	// a database that will not open still gives a bundle, and says why, without the path
	bad := filepath.Join(t.TempDir(), "SECRETDIR-bad", "nope.db")
	out2 := filepath.Join(t.TempDir(), "b2.zip")
	if code, _, e := runCLI(t, "", "diag", "-db", bad, "-out", out2); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	zr2, _ := zip.OpenReader(out2)
	defer zr2.Close()
	for _, f := range zr2.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if strings.Contains(string(b), "SECRETDIR") {
			t.Errorf("%s of the second bundle names the folder:\n%s", f.Name, b)
		}
		if f.Name == "report.json" && !strings.Contains(string(b), "store_error") {
			t.Error("no store_error for a database that would not open")
		}
	}
	if code, out, _ := runCLI(t, "", "diag", "help"); code != 0 || !strings.Contains(out, "no task titles") {
		t.Fatal(out)
	}
	_ = time.Now
}

func openStoreForTest(ctx context.Context, db string) (*sqlstore.Store, error) {
	opt, err := withDeviceSigner(sqlstore.Options{})
	if err != nil {
		return nil, err
	}
	return sqlstore.Open(ctx, db, opt)
}

func TestBackupSaysSoAndExitsNonZeroWhenAnAttachmentIsDamaged(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "offgrid.db")
	st, err := sqlstore.Open(ctx, db, sqlstore.Options{NodeID: "n"})
	if err != nil {
		t.Fatal(err)
	}
	tk, _, _ := st.Create(ctx, task.NewTask{Title: "t", Priority: task.PriorityLow})
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}, bytes.Repeat([]byte{5}, 400)...)
	if _, err := st.AddAttachment(ctx, tk.ID, bytes.NewReader(jpeg), int64(len(jpeg)), "image/jpeg", "a.jpg"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	var blob string
	filepath.Walk(db+".blobs", func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && len(fi.Name()) == 62 {
			blob = p
		}
		return nil
	})
	b, _ := os.ReadFile(blob)
	b[100] ^= 1
	os.WriteFile(blob, b, 0o600)
	code, out, e := runCLI(t, "", "backup", "create", "-db", db, "-quick")
	if code != 1 || !strings.Contains(e, "damaged on disk") || !strings.Contains(out, "backup ") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}
