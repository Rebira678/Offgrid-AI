package sqlstore

import (
	"context"
	"fmt"
	"os"
	"time"
)

// ReadStats is what a monitoring process may learn about a database without owning it: it opens the file
// read-only (so it can never migrate, rebuild or write) and reads counts, versions and times. It holds no text a
// person typed.
type ReadStats struct {
	NodeID            string
	SchemaVersion     int
	LatestSchema      int // what this program would migrate to
	ProjectionVersion string
	Ops               int
	LastPos           int64
	AppliedPos        int64
	Newest            time.Time // wall time of the newest op stamp (zero when the log is empty)
	TasksByStatus     map[string]int
	Replicas          int
	StateHash         string // "" when the task view does not exist yet
	DBBytes           int64
	WALBytes          int64
}

// LatestSchemaVersion is the schema version this program migrates to.
func LatestSchemaVersion() int { return migrations[len(migrations)-1].Version }

// ReadStatsFile reads ReadStats from a database file. It does not run SQLite's integrity check (that reads
// every page: a backup does it, a scrape must not).
func ReadStatsFile(ctx context.Context, path string) (ReadStats, error) {
	st := ReadStats{TasksByStatus: map[string]int{}, LatestSchema: LatestSchemaVersion()}
	db, err := OpenReadOnly(path)
	if err != nil {
		return st, err
	}
	defer db.Close()
	fr, err := inspect(ctx, db)
	if err != nil {
		return st, err
	}
	st.NodeID, st.SchemaVersion, st.ProjectionVersion = fr.Node, fr.SchemaVersion, fr.ProjectionVersion
	st.Ops, st.LastPos, st.StateHash = fr.Ops, fr.LastPos, fr.StateHash
	var newest int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(ts), 0), COUNT(DISTINCT node_id) FROM ops`).Scan(&newest, &st.Replicas); err != nil {
		return st, err
	}
	if newest > 0 {
		st.Newest = fromNanos(newest)
	}
	var has int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('tasks','meta')`).Scan(&has); err != nil {
		return st, err
	}
	if has == 2 {
		if st.AppliedPos, err = appliedPos(ctx, db); err != nil {
			return st, fmt.Errorf("sqlstore: applied position: %w", err)
		}
		rows, err := db.QueryContext(ctx, `SELECT status, COUNT(*) FROM tasks WHERE deleted = 0 GROUP BY status`)
		if err != nil {
			return st, err
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			var n int
			if err := rows.Scan(&s, &n); err != nil {
				return st, err
			}
			st.TasksByStatus[s] = n
		}
		if err := rows.Err(); err != nil {
			return st, err
		}
	}
	if fi, err := os.Stat(path); err == nil {
		st.DBBytes = fi.Size()
	}
	if fi, err := os.Stat(path + "-wal"); err == nil {
		st.WALBytes = fi.Size()
	}
	return st, nil
}
