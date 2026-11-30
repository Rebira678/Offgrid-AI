package main

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"

	"offgrid/internal/diag"
	"offgrid/internal/doctor"
	"offgrid/internal/identity"
	"offgrid/internal/store/sqlstore"
)

// ---- backup

const backupHelp = `offgrid backup: copies you can restore from (Day 54).

  offgrid backup create  -db FILE [-out DIR] [-blobs=true] [-quick] [-keep N]
  offgrid backup verify  DIR
  offgrid backup restore -from DIR -db FILE [-force]
  offgrid backup list    -db FILE

create   Makes a consistent copy of the database (and, unless -blobs=false, the attachment files) while the node
         keeps running, then checks the copy: SQLite's integrity check, the task view hash, and (unless -quick)
         a replay of the whole log in a scratch database. A folder with its final name is complete; a crash
         leaves only a ".partial" folder, which the next backup removes. Default -out: FILE.backups/backup-TIME.
         -keep N then deletes older backup-* folders beyond the newest N (pre-upgrade copies are never deleted).
verify   Checks a backup folder against its own manifest. Changes nothing.
restore  Verifies the backup, replaces the database at FILE (needs -force if one exists; the old one is kept
         beside it, never deleted), restores the attachments, and checks the result replays to the same view.
         Stop offgrid first: a database another process holds is refused.
list     Shows the backups next to FILE, including the automatic copies made before an upgrade.

An upgrade that changes the database's schema makes its own copy first (FILE.backups/pre-upgrade-...) and
refuses to go on if it cannot.

A backup next to the database does not survive losing the disk. Copy FILE.backups to another device.`

func cmdBackup(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, backupHelp)
		return 0
	}
	switch args[0] {
	case "create":
		return backupCreate(args[1:], stdout, stderr)
	case "verify":
		return backupVerify(args[1:], stdout, stderr)
	case "restore":
		return backupRestore(args[1:], stdout, stderr)
	case "list":
		return backupList(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown backup command %q\n\n%s\n", args[0], backupHelp)
	return 2
}

func backupsDir(db string) string { return db + ".backups" }

func backupCreate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", os.Getenv("OFFGRID_DB"), dbHelp)
	out := fs.String("out", "", "the folder to make (default: FILE.backups/backup-TIME); it must not exist")
	blobs := fs.Bool("blobs", true, "include the attachment files")
	quick := fs.Bool("quick", false, "skip the replay of the log (faster; still checks integrity and the view hash)")
	keep := fs.Int("keep", 0, "after a good backup, keep only the newest N backup-* folders (0 keeps all)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *keep < 0 {
		fmt.Fprintln(stderr, "error: -keep cannot be negative")
		return 2
	}
	ctx := context.Background()
	st, code := openForAPI(ctx, *db, stderr)
	if st == nil {
		return code
	}
	defer st.Close()
	dest := *out
	if dest == "" {
		dest = filepath.Join(backupsDir(*db), "backup-"+time.Now().UTC().Format("20060102T150405Z"))
	}
	if n, err := sqlstore.SweepPartialBackups(filepath.Dir(dest)); err == nil && n > 0 {
		fmt.Fprintf(stderr, "removed %d unfinished backup folder(s) left by an earlier crash\n", n)
	}
	start := time.Now()
	m, err := st.Backup(ctx, dest, sqlstore.BackupOptions{Blobs: *blobs, Deep: !*quick, Reason: "manual", Program: version})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\nNo backup was made.\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "backup %s\n", dest)
	printManifest(stdout, m)
	fmt.Fprintf(stdout, "  took %s\n", time.Since(start).Round(time.Millisecond))
	for _, h := range m.Blobs.Damaged {
		fmt.Fprintf(stderr, "warning: attachment %s is damaged on disk and was left out of the backup. Run: offgrid store -db FILE blobs verify\n", h)
	}
	if *keep > 0 && *out == "" {
		n, err := pruneBackups(backupsDir(*db), *keep)
		if err != nil {
			fmt.Fprintf(stderr, "warning: could not remove old backups: %v\n", err)
		} else if n > 0 {
			fmt.Fprintf(stdout, "  removed %d older backup(s), keeping %d\n", n, *keep)
		}
	}
	if len(m.Blobs.Damaged) > 0 {
		return 1
	}
	return 0
}

func printManifest(w io.Writer, m sqlstore.BackupManifest) {
	check := "integrity and view hash checked"
	if m.Replayed {
		check = "integrity, view hash and a full replay of the log checked"
	}
	fmt.Fprintf(w, "  node %s, schema %d, %d ops, database %s", m.Node, m.SchemaVersion, m.Ops, humanBytes(m.DBBytes))
	if m.Blobs.Included {
		fmt.Fprintf(w, ", %d attachment(s) %s", m.Blobs.Count, humanBytes(m.Blobs.Bytes))
	}
	fmt.Fprintf(w, "\n  %s\n", check)
	if m.StateHash != "" {
		fmt.Fprintf(w, "  state hash %s\n", m.StateHash)
	}
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// pruneBackups removes the oldest backup-* folders beyond keep. Only folders that hold a manifest are touched,
// and "pre-upgrade-*" folders are never touched.
func pruneBackups(dir string, keep int) (int, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var names []string
	for _, e := range ents {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "backup-") || strings.HasSuffix(e.Name(), ".partial") {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "manifest.json")); err != nil {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names) // the names are UTC timestamps, so name order is time order
	removed := 0
	for len(names)-removed > keep {
		if err := os.RemoveAll(filepath.Join(dir, names[removed])); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func backupVerify(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: offgrid backup verify DIR")
		return 2
	}
	m, err := sqlstore.VerifyBackup(context.Background(), args[0])
	if err != nil {
		fmt.Fprintf(stderr, "NOT USABLE: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "ok: %s (%s, made %s)\n", args[0], m.Reason, m.Created.Local().Format("2006-01-02 15:04"))
	printManifest(stdout, m)
	return 0
}

func backupRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "the backup folder")
	db := fs.String("db", os.Getenv("OFFGRID_DB"), "the database to make or replace (default: $OFFGRID_DB)")
	force := fs.Bool("force", false, "replace an existing database (it is kept beside the new one)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *from == "" || *db == "" {
		fmt.Fprintln(stderr, "usage: offgrid backup restore -from DIR -db FILE [-force]")
		return 2
	}
	rep, err := sqlstore.Restore(context.Background(), *from, *db, sqlstore.RestoreOptions{Force: *force})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "restored %s to %s\n", *from, *db)
	printManifest(stdout, rep.Manifest)
	if rep.StateHashChecked {
		fmt.Fprintln(stdout, "  the restored task view has exactly the backup's hash")
	} else {
		fmt.Fprintln(stdout, "  the backup is from an older schema or view version: the view was rebuilt from the log (the log itself was checked)")
	}
	if rep.BlobsRestored > 0 {
		fmt.Fprintf(stdout, "  %d attachment file(s) restored\n", rep.BlobsRestored)
	}
	if rep.KeptAt != "" {
		fmt.Fprintf(stdout, "  the database it replaced is kept in %s (delete it yourself when you are sure)\n", rep.KeptAt)
	}
	if rep.Replicas > 1 {
		fmt.Fprintf(stdout, "\nIMPORTANT: this log holds ops from %d replicas, so other devices may hold newer ops from THIS one.\nRun a sync with them BEFORE you add or change anything here. Writing first can reuse sequence numbers\nthat a peer already has, and the two logs will then disagree.\n", rep.Replicas)
	}
	return 0
}

func backupList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", os.Getenv("OFFGRID_DB"), dbHelp)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *db == "" {
		fmt.Fprintln(stderr, "error: use -db FILE or set OFFGRID_DB")
		return 2
	}
	dir := backupsDir(*db)
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(ents) == 0) {
		fmt.Fprintf(stdout, "no backups in %s\n", dir)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".partial") {
			fmt.Fprintf(stdout, "%-48s unfinished (a crashed backup; the next one removes it)\n", e.Name())
			continue
		}
		m, err := sqlstore.ReadBackupManifest(filepath.Join(dir, e.Name()))
		if err != nil {
			fmt.Fprintf(stdout, "%-48s no readable manifest\n", e.Name())
			continue
		}
		extra := ""
		if m.Blobs.Included {
			extra = fmt.Sprintf(", %d attachments", m.Blobs.Count)
		}
		fmt.Fprintf(stdout, "%-48s %s  schema %d, %d ops, %s%s\n", e.Name(), m.Created.Local().Format("2006-01-02 15:04"), m.SchemaVersion, m.Ops, humanBytes(m.DBBytes), extra)
	}
	return 0
}

// ---- diag

const diagHelp = `offgrid diag -db FILE [-out FILE.zip] [-hooks FILE]

Writes a support bundle you can attach to a bug report. It holds versions, the doctor's findings and counts
(tasks by status, ops, notes, attachments, members). It holds no task titles, sites, notes, attachment names,
member names, keys, session secrets, webhook URLs or environment variable values: see README.txt inside it, and
unzip it to check. Default -out: offgrid-diag-TIME.zip in the current folder.`

func cmdDiag(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diag", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", os.Getenv("OFFGRID_DB"), dbHelp)
	out := fs.String("out", "", "the zip to write")
	hooks := fs.String("hooks", "", "the webhooks file (default: webhooks.json next to the database)")
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, diagHelp)
		return 0
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	in := diag.Inputs{Version: version, DBPath: *db, Env: os.Environ(), Now: time.Now()}
	if *db != "" {
		in.HooksPath = hooksPath(*hooks, *db)
		in.Files = []string{filepath.Join(filepath.Dir(*db), "phone-session.key"), filepath.Join(filepath.Dir(*db), "device.key")}
		if p := os.Getenv("OFFGRID_IDENTITY_KEY"); p != "" {
			in.Files = append(in.Files, p)
		}
		st, err := openExistingStore(ctx, *db, sqlstore.Options{})
		if err != nil {
			in.StoreErr = err
		} else {
			defer st.Close()
			in.Store = st
		}
	}
	in.Doctor = doctor.Run(ctx, doctor.Options{DBPath: *db, Listen: nil, MinFree: 50 << 20, Deep: *db != "", Version: version})
	zipBytes, err := diag.Build(ctx, in)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	dest := *out
	if dest == "" {
		dest = "offgrid-diag-" + time.Now().UTC().Format("20060102T150405Z") + ".zip"
	}
	if err := writeFileAtomic(dest, zipBytes, 0o600); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s (%s). Unzip it and read report.json before you send it if you like.\n", dest, humanBytes(int64(len(zipBytes))))
	return 0
}

// writeFileAtomic writes to a temp file in the same folder, flushes it, and renames it into place.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error { tmp.Close(); os.Remove(name); return err }
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// ---- init

//go:embed deploy/*.tmpl
var deployFS embed.FS

const initHelp = `offgrid init [-dir DIR] [-label NAME] [-profile full|light] [-user NAME] [-bin PATH] [-yes]

Sets up a node on this machine. It never replaces anything that exists, so it is safe to run again.
  1. makes the data folder (mode 700)
  2. makes this device's key (DIR/device.key) if there is none
  3. makes the database and founds the membership, with this device as the first admin, if there is none
  4. writes DIR/offgrid.env (OFFGRID_DB, OFFGRID_IDENTITY_KEY, OFFGRID_PROFILE) if there is none
  5. writes systemd unit files to DIR/systemd/ (it does not install them)
  6. runs the readiness checks and says what to do next

Without -yes it asks for the folder, a name for this device and the profile, and Enter takes the default.
Default folder: $OFFGRID_HOME, else ~/.local/share/offgrid.`

type initAnswers struct {
	Dir, Label, Profile, User, Bin string
}

func cmdInit(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "the data folder")
	label := fs.String("label", "", "a name for this device (the first admin), e.g. the site or the laptop")
	profile := fs.String("profile", "", "full (a local model may run here) or light (a small box)")
	user := fs.String("user", "offgrid", "the account the service runs as (in the unit files)")
	bin := fs.String("bin", "", "where the offgrid program is installed (default: the one running now)")
	yes := fs.Bool("yes", false, "ask nothing; use the flags and the defaults")
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, initHelp)
		return 0
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a := initAnswers{Dir: *dir, Label: *label, Profile: *profile, User: *user, Bin: *bin}
	if a.Dir == "" {
		a.Dir = defaultHome()
	}
	if a.Label == "" {
		a.Label = "founder"
	}
	if a.Profile == "" {
		a.Profile = "full"
	}
	if !*yes {
		rd := bufio.NewReader(stdin)
		ask := func(q, def string) string {
			fmt.Fprintf(stdout, "%s [%s]: ", q, def)
			line, _ := rd.ReadString('\n')
			if line = strings.TrimSpace(line); line != "" {
				return line
			}
			return def
		}
		if *dir == "" {
			a.Dir = ask("Where should this node keep its data?", a.Dir)
		}
		if *label == "" {
			a.Label = ask("A name for this device (you are its first admin)", a.Label)
		}
		if *profile == "" {
			a.Profile = ask("Profile: full (a local model may run here) or light (a small box)", a.Profile)
		}
		fmt.Fprintln(stdout)
	}
	if a.Profile != "full" && a.Profile != "light" {
		fmt.Fprintf(stderr, "error: profile must be full or light, not %q\n", a.Profile)
		return 2
	}
	if strings.ContainsAny(a.User, " \t\n") || a.User == "" {
		fmt.Fprintln(stderr, "error: -user must be one account name")
		return 2
	}
	if a.Bin == "" {
		if exe, err := os.Executable(); err == nil {
			a.Bin = exe
		} else {
			a.Bin = "/usr/local/bin/offgrid"
		}
	}
	abs, err := filepath.Abs(a.Dir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	a.Dir = abs
	return runInit(context.Background(), a, stdout, stderr)
}

func defaultHome() string {
	if h := os.Getenv("OFFGRID_HOME"); h != "" {
		return h
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "offgrid")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "share", "offgrid")
	}
	return "offgrid-data"
}

func runInit(ctx context.Context, a initAnswers, stdout, stderr io.Writer) int {
	if strings.ContainsAny(a.Dir, " \t\n\"'$`\\%") {
		fmt.Fprintf(stderr, "error: the folder %q has a space or a shell character in its name; unit files and the env file cannot quote it safely. Choose another\n", a.Dir)
		return 2
	}
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	say := func(format string, v ...any) { fmt.Fprintf(stdout, "  "+format+"\n", v...) }
	fmt.Fprintf(stdout, "Setting up Offgrid in %s\n", a.Dir)

	keyPath := filepath.Join(a.Dir, "device.key")
	id, created, err := identity.LoadOrCreate(keyPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: device key %s: %v\n", keyPath, err)
		return 1
	}
	if created {
		say("made this device's key: %s (device ID %s). Back this file up somewhere private.", keyPath, id.ID())
	} else {
		say("kept the existing device key (device ID %s)", id.ID())
	}

	dbPath := filepath.Join(a.Dir, "offgrid.db")
	_, statErr := os.Stat(dbPath)
	st, err := sqlstore.Open(ctx, dbPath, sqlstore.Options{Signer: id})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	rep, err := st.Members(ctx)
	if err != nil {
		st.Close()
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	switch {
	case len(rep.Members) == 0:
		if err := st.Found(ctx, a.Label); err != nil {
			st.Close()
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		say("made the database and founded the membership: %q is the first admin", a.Label)
	case statErr == nil:
		say("kept the existing database (%d member(s) enrolled)", len(rep.Members))
	}
	st.Close()

	envPath := filepath.Join(a.Dir, "offgrid.env")
	envBody := fmt.Sprintf("# Written by offgrid init. Load it in a shell with:  set -a; . %s; set +a\nOFFGRID_DB=%s\nOFFGRID_IDENTITY_KEY=%s\nOFFGRID_PROFILE=%s\n", envPath, dbPath, keyPath, a.Profile)
	if wrote, err := writeIfMissing(envPath, []byte(envBody), 0o600); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	} else if wrote {
		say("wrote %s", envPath)
	} else {
		say("kept the existing %s", envPath)
	}

	sd := filepath.Join(a.Dir, "systemd")
	if err := os.MkdirAll(sd, 0o755); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	for _, name := range []string{"offgrid-node.service", "offgrid-backup.service", "offgrid-backup.timer"} {
		raw, _ := deployFS.ReadFile("deploy/" + name + ".tmpl")
		tpl := template.Must(template.New(name).Parse(string(raw)))
		var b strings.Builder
		if err := tpl.Execute(&b, a); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		wrote, err := writeIfMissing(filepath.Join(sd, name), []byte(b.String()), 0o644)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if wrote {
			say("wrote %s", filepath.Join(sd, name))
		}
	}

	fmt.Fprintln(stdout, "\nReadiness checks:")
	checks := doctor.Run(ctx, doctor.Options{DBPath: dbPath, MinFree: 50 << 20, Version: version})
	for _, c := range checks {
		if c.Level != doctor.Pass {
			fmt.Fprintf(stdout, "  %s %s: %s\n", c.Status, c.Name, c.Detail)
		}
	}
	pass, warn, fail := doctor.Summarize(checks)
	fmt.Fprintf(stdout, "  %d passed, %d warning(s), %d failed\n", pass, warn, fail)

	fmt.Fprintf(stdout, `
Next:
  set -a; . %s; set +a                       # use this node from this shell
  offgrid phone pair -db "$OFFGRID_DB"           # a code to pair a phone
  offgrid backup create -db "$OFFGRID_DB"        # your first backup
  sudo cp %s/offgrid-* /etc/systemd/system/   # run it as a service (read the comments in the files first)
Also: copy %s/device.key and %s.backups to another device. Losing the key means this device gets a new identity.
`, envPath, sd, a.Dir, dbPath)
	if fail > 0 {
		return 1
	}
	return 0
}

// writeIfMissing writes the file only if it does not exist (never replaces), and says whether it did.
func writeIfMissing(path string, data []byte, mode os.FileMode) (bool, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return false, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}
