package sqlstore

import (
	"context"
	"sort"
	"strconv"
	"time"
)

// StoreDiag is what a support bundle may say about a database. It is built from counts, versions and identifiers
// only: there is no field that can hold a task title, a site, a note, an attachment name or a member's label, so
// the bundle cannot leak them by accident. Add a field here only after asking "could this ever be text a person
// typed?".
type StoreDiag struct {
	NodeID            string         `json:"node_id"`
	SchemaVersion     int            `json:"schema_version"`
	ProjectionVersion string         `json:"projection_version"`
	Ops               int            `json:"ops"`
	LastPos           int64          `json:"last_pos"`
	AppliedPos        int64          `json:"applied_pos"`
	StateHash         string         `json:"state_hash"`
	ClockAheadSeconds int64          `json:"clock_ahead_seconds"`
	TasksByStatus     map[string]int `json:"tasks_by_status"`
	TasksByPriority   map[string]int `json:"tasks_by_priority"`
	Notes             int            `json:"notes"`
	Attachments       int            `json:"attachments"`
	AttachmentBytes   int64          `json:"attachment_bytes"`
	OpKinds           map[string]int `json:"op_kinds"`
	OpBytes           int64          `json:"op_bytes"`
	ActiveDays        int            `json:"active_days"`
	Replicas          []ReplicaDiag  `json:"replicas"`
	Members           MembersDiag    `json:"members"`
	Retrochained      int            `json:"ops_chained_after_the_fact"`
	BlobFiles         int            `json:"blob_files"`
	BlobBytes         int64          `json:"blob_bytes"`
	BlobsDamaged      int            `json:"blobs_damaged"`
}

// ReplicaDiag is one replica whose ops are in the log.
type ReplicaDiag struct {
	Node   string `json:"node"`
	MaxSeq int64  `json:"max_seq"`
}

// MembersDiag counts members by role. Device IDs are cut to a short prefix: enough to tell devices apart in a
// conversation, not a full identifier. Labels (people's names, "Ana's phone") are never included.
type MembersDiag struct {
	Admins  int          `json:"admins"`
	Members int          `json:"members"`
	Revoked int          `json:"revoked"`
	Devices []DeviceDiag `json:"devices"`
}

// DeviceDiag is one enrolled device.
type DeviceDiag struct {
	Short   string `json:"device"`
	Role    string `json:"role"`
	Revoked bool   `json:"revoked"`
}

func shortDevice(d string) string {
	if len(d) > 12 {
		return d[:12] + "…"
	}
	return d
}

// Diagnostics gathers StoreDiag. It reads; it changes nothing.
func (s *Store) Diagnostics(ctx context.Context, now time.Time) (StoreDiag, error) {
	d := StoreDiag{TasksByStatus: map[string]int{}, TasksByPriority: map[string]int{}, OpKinds: map[string]int{}, Replicas: []ReplicaDiag{}}
	info, err := s.Info(ctx)
	if err != nil {
		return d, err
	}
	d.NodeID, d.SchemaVersion, d.ProjectionVersion = info.NodeID, info.SchemaVersion, info.ProjectionVersion
	d.Ops, d.LastPos, d.AppliedPos, d.StateHash = info.Ops, info.LastPos, info.AppliedPos, info.StateHash
	d.ClockAheadSeconds = int64(info.ClockAhead / time.Second)
	count := func(q string, into map[string]int) error {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return err
			}
			into[k] = n
		}
		return rows.Err()
	}
	if err := count(`SELECT status, COUNT(*) FROM tasks WHERE deleted = 0 GROUP BY status`, d.TasksByStatus); err != nil {
		return d, err
	}
	if err := count(`SELECT priority, COUNT(*) FROM tasks WHERE deleted = 0 GROUP BY priority`, d.TasksByPriority); err != nil {
		return d, err
	}
	if err := count(`SELECT kind, COUNT(*) FROM ops GROUP BY kind`, d.OpKinds); err != nil {
		return d, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_notes WHERE removed = 0`).Scan(&d.Notes); err != nil {
		return d, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size), 0) FROM attachments`).Scan(&d.Attachments, &d.AttachmentBytes); err != nil {
		return d, err
	}
	g, err := s.Growth(ctx, now)
	if err != nil {
		return d, err
	}
	d.OpBytes, d.ActiveDays = g.OpBytes, int(g.ActiveDays)
	rows, err := s.db.QueryContext(ctx, `SELECT node_id, max_seq FROM op_summary ORDER BY node_id`)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var r ReplicaDiag
		if err := rows.Scan(&r.Node, &r.MaxSeq); err != nil {
			rows.Close()
			return d, err
		}
		d.Replicas = append(d.Replicas, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return d, err
	}
	rep, err := s.Members(ctx)
	if err != nil {
		return d, err
	}
	for _, m := range rep.Members {
		switch {
		case m.Revoked:
			d.Members.Revoked++
		case m.Role == RoleAdmin:
			d.Members.Admins++
		default:
			d.Members.Members++
		}
		d.Members.Devices = append(d.Members.Devices, DeviceDiag{Short: shortDevice(m.Device), Role: string(m.Role), Revoked: m.Revoked})
	}
	sort.Slice(d.Members.Devices, func(i, j int) bool { return d.Members.Devices[i].Short < d.Members.Devices[j].Short })
	if v, ok, _ := getMeta(ctx, s.db, metaRetroChained); ok {
		d.Retrochained, _ = strconv.Atoi(v)
	}
	if s.blobDir != "" {
		_ = walkBlobs(s.blobDir, func(hash, path string, size int64) error {
			if checkBlobFile(path, hash) != nil {
				d.BlobsDamaged++
				return nil
			}
			d.BlobFiles++
			d.BlobBytes += size
			return nil
		})
	}
	return d, nil
}
