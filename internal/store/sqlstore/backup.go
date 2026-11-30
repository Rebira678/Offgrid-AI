package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"offgrid/internal/blobstore"
)

// A backup is a folder:
//
//	offgrid.db     a consistent copy of the database (SQLite VACUUM INTO: one transaction, no half-written state)
//	manifest.json  what the copy should contain, and its SHA-256
//	blobs/xx/...   the attachment files, each named by its own SHA-256 (only if asked for)
//
// It is built in "<name>.partial" and renamed into place only when complete and verified, so a folder with the
// final name is whole, and a crash leaves at most a ".partial" folder that the next backup removes.
const (
	backupFormat   = 1
	backupDBFile   = "offgrid.db"
	backupManifest = "manifest.json"
	backupBlobsDir = "blobs"
)

// BackupManifest is manifest.json.
type BackupManifest struct {
	Format            int       `json:"format"`
	Created           time.Time `json:"created"`
	Reason            string    `json:"reason"`
	Program           string    `json:"program,omitempty"`
	Node              string    `json:"node"`
	SchemaVersion     int       `json:"schema_version"`
	ProjectionVersion string    `json:"projection_version,omitempty"`
	Ops               int       `json:"ops"`
	LastPos           int64     `json:"last_pos"`
	// StateHash fingerprints the task view in the copy. Empty when the copy is of a schema old enough to have no
	// view yet (a pre-upgrade backup of a very old database).
	StateHash string      `json:"state_hash,omitempty"`
	DBBytes   int64       `json:"db_bytes"`
	DBSHA256  string      `json:"db_sha256"`
	Blobs     BlobSummary `json:"blobs"`
	// Replayed is true when the copy was opened as a scratch database and its log, hash chain, signatures and
	// view were recomputed from scratch (Verify), not just read.
	Replayed bool `json:"replayed"`
}

// BlobSummary says what the blobs folder of a backup holds.
type BlobSummary struct {
	Included bool     `json:"included"`
	Count    int      `json:"count"`
	Bytes    int64    `json:"bytes"`
	Damaged  []string `json:"damaged,omitempty"` // blobs whose bytes no longer match their name, left out of the backup
}

// BackupOptions says what a backup contains and how hard it is checked.
type BackupOptions struct {
	Blobs   bool   // copy the attachment files too
	Deep    bool   // replay the copy in a scratch database (Verify)
	Reason  string // shown in the manifest ("manual", "pre-upgrade v5 to v8")
	Program string // the program version, for the manifest
}

// FileReport is what InspectFile found in a database file without changing it.
type FileReport struct {
	SchemaVersion     int
	ProjectionVersion string
	Node              string
	Ops               int
	LastPos           int64
	StateHash         string // "" when the file has no task view yet
}

// InspectFile opens a database file read-only and checks SQLite's own integrity, then reports its schema version,
// size of the log and the hash of its task view.
func InspectFile(ctx context.Context, path string) (FileReport, error) {
	var r FileReport
	db, err := OpenReadOnly(path)
	if err != nil {
		return r, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return r, fmt.Errorf("sqlstore: integrity check: %w", err)
	}
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			return r, err
		}
		if line != "ok" && len(problems) < 5 {
			problems = append(problems, line)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return r, err
	}
	if len(problems) > 0 {
		return r, fmt.Errorf("sqlstore: SQLite says %s is damaged: %s", filepath.Base(path), strings.Join(problems, "; "))
	}
	return inspect(ctx, db)
}

func inspect(ctx context.Context, x execer) (FileReport, error) {
	var r FileReport
	var tables, hasMeta int
	if err := x.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(name = 'meta'), 0) FROM sqlite_master WHERE type='table' AND name IN ('ops','meta','schema_migrations')`).Scan(&tables, &hasMeta); err != nil {
		return r, err
	}
	// meta arrived in schema 2, so a schema 1 database has none
	if tables-hasMeta != 2 {
		return r, errors.New("sqlstore: this file is not an Offgrid database (no ops or schema_migrations table)")
	}
	var err error
	if r.SchemaVersion, err = schemaVersion(ctx, x); err != nil {
		return r, err
	}
	if err = x.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(pos), 0) FROM ops`).Scan(&r.Ops, &r.LastPos); err != nil {
		return r, err
	}
	if hasMeta == 1 {
		if r.Node, _, err = getMeta(ctx, x, "node_id"); err != nil {
			return r, err
		}
		if r.ProjectionVersion, _, err = getMeta(ctx, x, "projection_version"); err != nil {
			return r, err
		}
	}
	var present int
	if err = x.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('tasks', 'task_notes', 'answers', 'suggestions', 'attachments')`).Scan(&present); err != nil {
		return r, err
	}
	if present == 5 {
		if r.StateHash, err = stateHash(ctx, x); err != nil {
			return r, err
		}
	}
	return r, nil
}

// Backup writes a verified backup of this database to dest (a folder that must not exist yet).
func (s *Store) Backup(ctx context.Context, dest string, o BackupOptions) (BackupManifest, error) {
	return backupCore(ctx, s.db, s.blobDir, dest, o)
}

var backupMu sync.Mutex

func backupCore(ctx context.Context, db *sql.DB, blobDir, dest string, o BackupOptions) (m BackupManifest, err error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	dest, err = filepath.Abs(dest)
	if err != nil {
		return m, err
	}
	if _, err := os.Lstat(dest); err == nil {
		return m, fmt.Errorf("sqlstore: %s already exists; a backup never overwrites anything", dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return m, err
	}
	part := dest + ".partial"
	if err := os.RemoveAll(part); err != nil {
		return m, err
	}
	if err := os.Mkdir(part, 0o700); err != nil {
		return m, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(part)
		}
	}()
	dbPath := filepath.Join(part, backupDBFile)
	if _, err = db.ExecContext(ctx, `VACUUM INTO ?`, dbPath); err != nil {
		return m, fmt.Errorf("sqlstore: copy the database: %w", err)
	}
	if err = os.Chmod(dbPath, 0o600); err != nil {
		return m, err
	}
	if err = fsyncFile(dbPath); err != nil {
		return m, err
	}
	fr, err := InspectFile(ctx, dbPath)
	if err != nil {
		return m, fmt.Errorf("sqlstore: the copy does not check out: %w", err)
	}
	sum, size, err := hashFile(dbPath)
	if err != nil {
		return m, err
	}
	m = BackupManifest{Format: backupFormat, Created: time.Now().UTC(), Reason: o.Reason, Program: o.Program, Node: fr.Node,
		SchemaVersion: fr.SchemaVersion, ProjectionVersion: fr.ProjectionVersion, Ops: fr.Ops, LastPos: fr.LastPos,
		StateHash: fr.StateHash, DBBytes: size, DBSHA256: sum}
	if o.Blobs && blobDir != "" {
		if m.Blobs, err = copyBlobs(ctx, blobDir, filepath.Join(part, backupBlobsDir)); err != nil {
			return m, err
		}
		m.Blobs.Included = true
	}
	if o.Deep {
		if err = replayCopy(ctx, dbPath, m); err != nil {
			return m, err
		}
		m.Replayed = true
	}
	j, _ := json.MarshalIndent(m, "", "  ")
	mp := filepath.Join(part, backupManifest)
	if err = os.WriteFile(mp, append(j, '\n'), 0o600); err != nil {
		return m, err
	}
	if err = fsyncFile(mp); err != nil {
		return m, err
	}
	if err = syncTree(part); err != nil {
		return m, err
	}
	if err = os.Rename(part, dest); err != nil {
		return m, err
	}
	fsyncDir(filepath.Dir(dest))
	return m, nil
}

// replayCopy opens a scratch copy of the backed-up file as a store and recomputes everything from the log.
func replayCopy(ctx context.Context, dbPath string, m BackupManifest) error {
	dir, err := os.MkdirTemp(filepath.Dir(dbPath), ".verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	scratch := filepath.Join(dir, backupDBFile)
	if err := copyNew(dbPath, scratch); err != nil {
		return err
	}
	st, err := Open(ctx, scratch, Options{MustExist: true, SkipUpgradeBackup: true})
	if err != nil {
		return fmt.Errorf("sqlstore: the copy will not open: %w", err)
	}
	defer st.Close()
	rep, err := st.Verify(ctx)
	if err != nil {
		return fmt.Errorf("sqlstore: the copy does not verify: %w", err)
	}
	if rep.Ops != m.Ops {
		return fmt.Errorf("sqlstore: the copy holds %d ops, the original had %d", rep.Ops, m.Ops)
	}
	if m.StateHash != "" && rep.LiveHash != m.StateHash {
		return fmt.Errorf("sqlstore: the copy's task view hashes to %s, the original's to %s", rep.LiveHash, m.StateHash)
	}
	return nil
}

// ReadBackupManifest reads the manifest of a backup folder without checking anything else.
func ReadBackupManifest(dir string) (BackupManifest, error) {
	var m BackupManifest
	b, err := os.ReadFile(filepath.Join(dir, backupManifest))
	if err != nil {
		return m, fmt.Errorf("sqlstore: %s is not a backup folder: %w", dir, err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("sqlstore: the manifest in %s is damaged: %w", dir, err)
	}
	if m.Format != backupFormat {
		return m, fmt.Errorf("sqlstore: %s is backup format %d; this program reads format %d", dir, m.Format, backupFormat)
	}
	return m, nil
}

// VerifyBackup checks a backup folder against its own manifest: the database file's size and SHA-256, SQLite's
// integrity check, the log size and the task view hash, and every blob against its name. It changes nothing.
func VerifyBackup(ctx context.Context, dir string) (BackupManifest, error) {
	m, err := ReadBackupManifest(dir)
	if err != nil {
		return m, err
	}
	dbPath := filepath.Join(dir, backupDBFile)
	sum, size, err := hashFile(dbPath)
	if err != nil {
		return m, fmt.Errorf("sqlstore: the backup's database is unreadable: %w", err)
	}
	if size != m.DBBytes || sum != m.DBSHA256 {
		return m, fmt.Errorf("sqlstore: the backup's database file does not match its manifest (changed or damaged since it was made)")
	}
	fr, err := InspectFile(ctx, dbPath)
	if err != nil {
		return m, err
	}
	if fr.SchemaVersion != m.SchemaVersion || fr.Ops != m.Ops {
		return m, fmt.Errorf("sqlstore: the backup holds schema %d with %d ops; the manifest says %d with %d", fr.SchemaVersion, fr.Ops, m.SchemaVersion, m.Ops)
	}
	if m.StateHash != "" && fr.StateHash != m.StateHash {
		return m, fmt.Errorf("sqlstore: the backup's task view hashes to %s, not the %s in the manifest", fr.StateHash, m.StateHash)
	}
	if m.Blobs.Included {
		count, bytes := 0, int64(0)
		err := walkBlobs(filepath.Join(dir, backupBlobsDir), func(hash, path string, n int64) error {
			if err := checkBlobFile(path, hash); err != nil {
				return fmt.Errorf("sqlstore: backup blob %s: %w", hash, err)
			}
			count++
			bytes += n
			return nil
		})
		if err != nil {
			return m, err
		}
		if count != m.Blobs.Count || bytes != m.Blobs.Bytes {
			return m, fmt.Errorf("sqlstore: the backup holds %d blobs (%d bytes); the manifest says %d (%d)", count, bytes, m.Blobs.Count, m.Blobs.Bytes)
		}
	}
	return m, nil
}

// RestoreOptions controls Restore.
type RestoreOptions struct {
	Force bool // replace an existing database (it is kept beside the new one, never deleted)
}

// RestoreReport says what a restore did.
type RestoreReport struct {
	Manifest BackupManifest
	// KeptAt is where the database that was replaced now lives ("" if there was none).
	KeptAt string
	// StateHashChecked is false when the backup is of an older schema or task-view version: the view is rebuilt
	// from the log on the way in, so its hash is not comparable. The log itself (ops count, chain, signatures) is.
	StateHashChecked bool
	Replicas         int // distinct replicas whose ops are in the log: more than one means peers may hold newer ops
	BlobsRestored    int
}

// ErrRestoreExists means the target database is there and Force was not given.
var ErrRestoreExists = errors.New("sqlstore: the database already exists")

// ErrInUse means another process holds the database.
var ErrInUse = errors.New("sqlstore: the database is in use by another process")

// Restore puts the backup in dir at dbPath. It verifies the backup first, never deletes the database it replaces,
// swaps the new file in atomically, and then opens the result and checks that its log replays to the same view.
// If that check fails the old database is put back.
func Restore(ctx context.Context, dir, dbPath string, o RestoreOptions) (rep RestoreReport, err error) {
	m, err := VerifyBackup(ctx, dir)
	if err != nil {
		return rep, fmt.Errorf("the backup is not usable, so nothing was changed: %w", err)
	}
	rep.Manifest = m
	if latest := migrations[len(migrations)-1].Version; m.SchemaVersion > latest {
		return rep, fmt.Errorf("%w: the backup is schema %d, this program knows up to %d. Nothing was changed", ErrNewerSchema, m.SchemaVersion, latest)
	}
	dbPath, err = filepath.Abs(dbPath)
	if err != nil {
		return rep, err
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return rep, err
	}
	_, statErr := os.Lstat(dbPath)
	existed := statErr == nil
	if existed && !o.Force {
		return rep, fmt.Errorf("%w: %s. To replace it add -force (the current one is kept beside it, not deleted). Nothing was changed", ErrRestoreExists, dbPath)
	}
	var aside string
	if existed {
		if err := quiesce(ctx, dbPath); err != nil {
			return rep, err
		}
		aside = fmt.Sprintf("%s.before-restore-%s", dbPath, time.Now().UTC().Format("20060102T150405Z"))
		if err := os.Mkdir(aside, 0o700); err != nil {
			return rep, err
		}
		for _, suf := range []string{"", "-wal", "-shm"} {
			src := dbPath + suf
			if _, e := os.Lstat(src); e == nil {
				if err := os.Rename(src, filepath.Join(aside, filepath.Base(src))); err != nil {
					putBack(dbPath, aside)
					return rep, err
				}
			}
		}
		rep.KeptAt = aside
	}
	undo := func(cause error) (RestoreReport, error) {
		for _, suf := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(dbPath + suf)
		}
		if aside != "" {
			putBack(dbPath, aside)
			return rep, fmt.Errorf("%w. The previous database was put back", cause)
		}
		return rep, fmt.Errorf("%w. The restored file was removed", cause)
	}
	tmp := dbPath + ".restoring"
	if err := copyNew(filepath.Join(dir, backupDBFile), tmp); err != nil {
		_ = os.Remove(tmp)
		return undo(err)
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		_ = os.Remove(tmp)
		return undo(err)
	}
	fsyncDir(filepath.Dir(dbPath))
	if m.Blobs.Included {
		n, err := restoreBlobs(ctx, filepath.Join(dir, backupBlobsDir), dbPath+".blobs")
		if err != nil {
			return undo(err)
		}
		rep.BlobsRestored = n
	}
	st, err := Open(ctx, dbPath, Options{MustExist: true})
	if err != nil {
		return undo(fmt.Errorf("the restored database will not open: %w", err))
	}
	defer st.Close()
	info, err := st.Info(ctx)
	if err != nil {
		return undo(err)
	}
	if info.Ops != m.Ops {
		return undo(fmt.Errorf("the restored database holds %d ops, the backup %d", info.Ops, m.Ops))
	}
	vr, err := st.Verify(ctx)
	if err != nil {
		return undo(fmt.Errorf("the restored database does not verify: %w", err))
	}
	if m.StateHash != "" && m.ProjectionVersion == info.ProjectionVersion {
		if vr.LiveHash != m.StateHash {
			return undo(fmt.Errorf("the restored task view hashes to %s, the backup's to %s", vr.LiveHash, m.StateHash))
		}
		rep.StateHashChecked = true
	}
	var nodes int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT node_id) FROM ops`).Scan(&nodes); err == nil {
		rep.Replicas = nodes
	}
	return rep, nil
}

// putBack returns the files in aside to dbPath's place.
func putBack(dbPath, aside string) {
	for _, suf := range []string{"", "-wal", "-shm"} {
		src := filepath.Join(aside, filepath.Base(dbPath)+suf)
		if _, e := os.Lstat(src); e == nil {
			_ = os.Rename(src, dbPath+suf)
		}
	}
	_ = os.Remove(aside)
}

// quiesce takes the write lock to prove no other process is using the database, then folds the write-ahead log
// into the main file so that the three files can be moved as one.
func quiesce(ctx context.Context, path string) error {
	db, err := OpenDB(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		errMsg := strings.ToLower(err.Error())
		if strings.Contains(errMsg, "locked") || strings.Contains(errMsg, "busy") {
			return fmt.Errorf("%w: stop offgrid (serve, web, phone, sync, hub) first. Nothing was changed", ErrInUse)
		}
		return err
	}
	if _, err := db.ExecContext(ctx, `ROLLBACK`); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("sqlstore: checkpoint: %w", err)
	}
	return nil
}

// ---- safety backup before an upgrade

// upgradeBackup makes the safety copy that must exist before any migration changes a database that holds data.
// It returns the folder ("" when none was needed).
func (s *Store) upgradeBackup(ctx context.Context, path string, opt Options) (string, error) {
	if opt.SkipUpgradeBackup || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return "", nil
	}
	var has int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('ops','schema_migrations')`).Scan(&has); err != nil || has != 2 {
		return "", err // a new database, or one that has never been migrated: nothing to lose
	}
	from, err := schemaVersion(ctx, s.db)
	if err != nil {
		return "", err
	}
	to := migrations[len(migrations)-1].Version
	if from == 0 || from >= to {
		return "", nil
	}
	var ops int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ops`).Scan(&ops); err != nil {
		return "", err
	}
	if ops == 0 {
		return "", nil
	}
	base := fmt.Sprintf("%s.backups/pre-upgrade-v%d-to-v%d-%s", path, from, to, time.Now().UTC().Format("20060102T150405Z"))
	dest := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(dest); err != nil {
			break
		}
		dest = fmt.Sprintf("%s-%d", base, i)
	}
	if _, err := backupCore(ctx, s.db, "", dest, BackupOptions{Reason: fmt.Sprintf("pre-upgrade v%d to v%d", from, to)}); err != nil {
		return "", fmt.Errorf("sqlstore: not upgrading the database from schema %d to %d, because the safety copy could not be made first (%w). Nothing was changed. Free some disk space, or copy %s somewhere safe and ask for help", from, to, err, path)
	}
	if opt.OnUpgrade != nil {
		opt.OnUpgrade(from, to, dest)
	}
	return dest, nil
}

// ---- files

func fsyncFile(p string) error {
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// fsyncDir flushes a directory's entries (a rename) to disk. Not every platform allows it; that is not an error.
func fsyncDir(p string) {
	if d, err := os.Open(p); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// syncTree flushes every file and folder under root.
func syncTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			fsyncDir(p)
			return nil
		}
		return fsyncFile(p)
	})
}

func hashFile(p string) (sum string, size int64, err error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}

// copyFile copies src to dst (which must not exist), mode 0600, and flushes it to disk.
func copyNew(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---- blobs

// walkBlobs calls fn for every blob file under dir (xx/yyyy...: a hash split after two characters). Names that
// are not a hash, and the store's temp folder, are ignored.
func walkBlobs(dir string, fn func(hash, path string, size int64) error) error {
	subs, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, sd := range subs {
		if !sd.IsDir() || len(sd.Name()) != 2 {
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, sd.Name()))
		if err != nil {
			return err
		}
		for _, f := range files {
			h := sd.Name() + f.Name()
			if f.IsDir() || !blobstore.ValidHash(h) {
				continue
			}
			info, err := f.Info()
			if err != nil {
				return err
			}
			if err := fn(h, filepath.Join(dir, sd.Name(), f.Name()), info.Size()); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkBlobFile(path, hash string) error {
	sum, _, err := hashFile(path)
	if err != nil {
		return err
	}
	if sum != hash {
		return errors.New("its bytes do not match its name")
	}
	return nil
}

// copyBlobs copies every sound blob in src to dst and records the ones that are damaged instead of copying them.
func copyBlobs(ctx context.Context, src, dst string) (BlobSummary, error) {
	var b BlobSummary
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return b, err
	}
	err := walkBlobs(src, func(hash, path string, _ int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := copyBlobChecked(path, filepath.Join(dst, hash[:2], hash[2:]), hash)
		switch {
		case errors.Is(err, errBlobDamaged):
			b.Damaged = append(b.Damaged, hash)
			return nil
		case errors.Is(err, fs.ErrNotExist):
			return nil // removed by a collection while we copied
		case err != nil:
			return err
		}
		b.Count++
		b.Bytes += n
		return nil
	})
	return b, err
}

var errBlobDamaged = errors.New("blob damaged")

// copyBlobChecked copies a blob and hashes it on the way, so what lands is what its name says or nothing.
func copyBlobChecked(src, dst, hash string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		_ = os.Remove(tmp)
		return 0, errBlobDamaged
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return n, nil
}

// restoreBlobs copies the blobs of a backup into the blob folder, skipping any already there.
func restoreBlobs(ctx context.Context, src, dst string) (int, error) {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return 0, err
	}
	n := 0
	err := walkBlobs(src, func(hash, path string, _ int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		to := filepath.Join(dst, hash[:2], hash[2:])
		if _, err := os.Lstat(to); err == nil {
			return nil
		}
		if _, err := copyBlobChecked(path, to, hash); err != nil {
			return fmt.Errorf("sqlstore: restore blob %s: %w", hash, err)
		}
		n++
		return nil
	})
	return n, err
}

// SweepPartialBackups removes the "<name>.partial" folders a crashed backup left in dir.
func SweepPartialBackups(dir string) (int, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".partial") {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
