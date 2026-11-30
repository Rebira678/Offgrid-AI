package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"offgrid/internal/blobstore"
	"offgrid/internal/jobqueue"
	"offgrid/internal/store/sqlstore"
)

// Volume is the free space on one volume.
type Volume struct{ Free, Total uint64 }

// Snapshot is everything the metrics, the readiness check and the alerts are computed from, read once.
type Snapshot struct {
	Now           time.Time
	Version       string
	StoreOK       bool
	StoreErrClass string // when !StoreOK: missing, locked, other
	Stats         sqlstore.ReadStats
	QueueKnown    bool
	Queue         jobqueue.Stats
	QueueReadyAge time.Duration
	Peers         []PeerStatus
	PeersIgnored  int
	Volumes       map[string]Volume
	BlobsPresent  bool
	BlobFiles     int
	BlobBytes     int64
	Process       ProcessStats
}

// ProcessStats describes the process that is serving the metrics, not the whole node: other processes
// (sync run, phone serve) have their own memory, which this one cannot see.
type ProcessStats struct {
	Uptime     time.Duration
	Goroutines int
	HeapBytes  uint64
	RSSBytes   uint64 // 0 where /proc is not available
}

// Config says where to look.
type Config struct {
	DB      string
	Queue   string // "" or a missing file: no queue metrics
	SyncDir string // default: SyncDir(DB)
	Version string
	Now     func() time.Time
	// TTL is how long a Snapshot is reused. A scrape every few seconds then reads the database once per TTL.
	TTL        time.Duration
	Thresholds Thresholds
	Started    time.Time
	Disk       func(dir string) (free, total uint64, err error) // nil: DiskSpace
}

// Collector reads and caches Snapshots.
type Collector struct {
	C  Config
	mu sync.Mutex
	at time.Time
	sn *Snapshot
}

func (c *Collector) now() time.Time {
	if c.C.Now != nil {
		return c.C.Now()
	}
	return time.Now()
}

// Snapshot returns a recent Snapshot, reading afresh if the cached one is older than TTL.
func (c *Collector) Snapshot(ctx context.Context) *Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := c.C.TTL
	if ttl == 0 {
		ttl = 5 * time.Second
	}
	if c.sn != nil && c.now().Sub(c.at) < ttl {
		return c.sn
	}
	c.sn, c.at = Collect(ctx, c.C), c.now()
	return c.sn
}

// Collect reads a Snapshot now.
func Collect(ctx context.Context, cfg Config) *Snapshot {
	now := time.Now
	if cfg.Now != nil {
		now = cfg.Now
	}
	s := &Snapshot{Now: now(), Version: cfg.Version, Volumes: map[string]Volume{}}
	stats, err := sqlstore.ReadStatsFile(ctx, cfg.DB)
	if err == nil {
		s.StoreOK, s.Stats = true, stats
	} else {
		s.StoreErrClass = errClass(err)
	}
	if cfg.Queue != "" {
		if q, age, ok := readQueue(ctx, cfg.Queue, s.Now); ok {
			s.QueueKnown, s.Queue, s.QueueReadyAge = true, q, age
		}
	}
	dir := cfg.SyncDir
	if dir == "" {
		dir = SyncDir(cfg.DB)
	}
	s.Peers, s.PeersIgnored = ReadPeers(dir)
	disk := cfg.Disk
	if disk == nil {
		disk = DiskSpace
	}
	dbDir := filepath.Dir(cfg.DB)
	if f, t, err := disk(dbDir); err == nil {
		s.Volumes["db"] = Volume{f, t}
	}
	blobDir := cfg.DB + ".blobs"
	if fi, err := os.Stat(blobDir); err == nil && fi.IsDir() {
		s.BlobsPresent = true
		s.BlobFiles, s.BlobBytes = countBlobs(blobDir)
		if f, t, err := disk(blobDir); err == nil {
			s.Volumes["blobs"] = Volume{f, t}
		}
	}
	s.Process = processStats(cfg.Started, s.Now)
	return s
}

func errClass(err error) string {
	if err == nil {
		return "none"
	}
	s := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, os.ErrNotExist) || os.IsNotExist(err) || strings.Contains(s, "no such file") || strings.Contains(s, "does not exist"):
		return "missing"
	case strings.Contains(s, "locked") || strings.Contains(s, "busy"):
		return "locked"
	}
	return "other"
}

// countBlobs counts blob files and bytes by listing, without reading them (a scrape must stay cheap).
func countBlobs(dir string) (files int, bytes int64) {
	subs, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, sd := range subs {
		if !sd.IsDir() || len(sd.Name()) != 2 {
			continue
		}
		ents, err := os.ReadDir(filepath.Join(dir, sd.Name()))
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() || !blobstore.ValidHash(sd.Name()+e.Name()) {
				continue
			}
			if fi, err := e.Info(); err == nil {
				files++
				bytes += fi.Size()
			}
		}
	}
	return files, bytes
}

func readQueue(ctx context.Context, path string, now time.Time) (jobqueue.Stats, time.Duration, bool) {
	if _, err := os.Stat(path); err != nil {
		return jobqueue.Stats{}, 0, false
	}
	db, err := sqlstore.OpenReadOnly(path)
	if err != nil {
		return jobqueue.Stats{}, 0, false
	}
	defer db.Close()
	q, err := jobqueue.NewReadOnly(ctx, db)
	if err != nil {
		return jobqueue.Stats{}, 0, false
	}
	st, err := q.Stats(ctx)
	if err != nil {
		return jobqueue.Stats{}, 0, false
	}
	var age time.Duration
	if st.Queued > 0 && !st.NextReady.IsZero() && now.After(st.NextReady) {
		age = now.Sub(st.NextReady)
	}
	return st, age, true
}

func processStats(started, now time.Time) ProcessStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	p := ProcessStats{Goroutines: runtime.NumGoroutine(), HeapBytes: ms.HeapAlloc, RSSBytes: rss()}
	if !started.IsZero() {
		p.Uptime = now.Sub(started)
	}
	return p
}

// rss reads the resident set size from /proc/self/statm (Linux). Elsewhere it is 0 and the gauge is left out.
func rss() uint64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	pages, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil {
		return 0
	}
	return pages * uint64(os.Getpagesize())
}

var _ = sql.ErrNoRows // keep database/sql imported for readers following OpenReadOnly's type

// fingerprint turns a state hash into a number a gauge can hold: its first 48 bits. Two nodes with the same task
// view have the same number, and the number needs no label, so it cannot multiply series.
func fingerprint(hash string) (float64, bool) {
	if len(hash) < 12 {
		return 0, false
	}
	v, err := strconv.ParseUint(hash[:12], 16, 64)
	if err != nil {
		return 0, false
	}
	return float64(v), true
}

// Metrics renders the snapshot and the alert states as Prometheus text. The returned problems list is
// whatever the builder dropped (it should always be empty: a test enforces that).
func Metrics(s *Snapshot, t Thresholds) (text string, problems []string) {
	b := NewBuilder()
	ver := s.Version
	if !verRe.MatchString(ver) {
		ver = "unknown"
	}
	b.Gauge("offgrid_build_info", "The program version (always 1).", 1, "version", ver, "go", goVersion())
	b.Gauge("offgrid_up", "1 if the database could be read just now.", boolf(s.StoreOK))
	b.Gauge("offgrid_scrape_timestamp_seconds", "When this snapshot was taken (Unix time).", float64(s.Now.Unix()))
	if s.StoreOK {
		st := s.Stats
		b.Gauge("offgrid_store_schema_version", "The database's schema version.", float64(st.SchemaVersion))
		b.Gauge("offgrid_store_latest_schema_version", "The schema version this program migrates to.", float64(st.LatestSchema))
		b.Gauge("offgrid_store_ops", "Ops in the log. Only ever grows.", float64(st.Ops))
		b.Gauge("offgrid_store_last_position", "Position of the newest op in the log.", float64(st.LastPos))
		b.Gauge("offgrid_store_projection_lag_ops", "Ops the task view has not yet applied (0 when caught up).", math.Max(0, float64(st.LastPos-st.AppliedPos)))
		b.Gauge("offgrid_store_replicas", "Replicas whose ops are in the log.", float64(st.Replicas))
		b.Gauge("offgrid_store_database_bytes", "Size of the database file.", float64(st.DBBytes))
		b.Gauge("offgrid_store_wal_bytes", "Size of the write-ahead log file.", float64(st.WALBytes))
		if !st.Newest.IsZero() {
			b.Gauge("offgrid_store_newest_op_age_seconds", "Seconds since the newest op's stamp (negative: stamped ahead of this clock).", s.Now.Sub(st.Newest).Seconds())
			b.Gauge("offgrid_clock_behind_log_seconds", "How far the newest op's stamp is ahead of this clock (0 if not ahead).", math.Max(0, st.Newest.Sub(s.Now).Seconds()))
		}
		for _, status := range []string{"open", "in_progress", "done"} {
			b.Gauge("offgrid_tasks", "Tasks by status.", float64(st.TasksByStatus[status]), "status", status)
		}
		if f, ok := fingerprint(st.StateHash); ok {
			b.Gauge("offgrid_store_state_fingerprint", "The first 48 bits of the task-view hash. Equal on two nodes with equal offgrid_store_ops means they agree.", f)
		}
	}
	b.Gauge("offgrid_clock_unix_seconds", "This machine's clock.", float64(s.Now.Unix()))
	if s.QueueKnown {
		for status, n := range map[string]int{"queued": s.Queue.Queued, "running": s.Queue.Running, "done": s.Queue.Done, "dead": s.Queue.Dead} {
			b.Gauge("offgrid_queue_jobs", "Jobs in the queue by status.", float64(n), "status", status)
		}
		b.Gauge("offgrid_queue_ready_age_seconds", "How long the oldest ready job has waited (0 if none is overdue).", s.QueueReadyAge.Seconds())
	}
	for _, p := range s.Peers {
		ref := p.LastOK
		if ref.IsZero() {
			ref = p.FirstSeen
		}
		b.Gauge("offgrid_sync_last_success_age_seconds", "Seconds since the last successful round with the peer (since first attempt if never).", math.Max(0, s.Now.Sub(ref).Seconds()), "peer", p.Peer)
		b.Gauge("offgrid_sync_consecutive_failures", "Failed rounds in a row with the peer.", float64(p.Failures), "peer", p.Peer)
		b.Gauge("offgrid_sync_last_round_seconds", "How long the peer's last round took.", float64(p.LastRoundMS)/1000, "peer", p.Peer)
		b.Gauge("offgrid_sync_last_error_class", "1 for the class of the peer's last error (none, offline, unreachable, timeout, auth, refused, other).", 1, "peer", p.Peer, "class", p.LastClass)
		b.Counter("offgrid_sync_rounds_total", "Sync rounds with the peer.", float64(p.Rounds), "peer", p.Peer)
		b.Counter("offgrid_sync_round_failures_total", "Failed sync rounds with the peer.", float64(p.RoundFailures), "peer", p.Peer)
		b.Counter("offgrid_sync_ops_total", "Ops moved to or from the peer.", float64(p.Pulled), "peer", p.Peer, "direction", "pulled")
		b.Counter("offgrid_sync_ops_total", "Ops moved to or from the peer.", float64(p.Pushed), "peer", p.Peer, "direction", "pushed")
	}
	b.Gauge("offgrid_sync_peers", "Peers with a status file.", float64(len(s.Peers)))
	b.Gauge("offgrid_sync_peers_ignored", "Peer status files beyond the limit, not shown.", float64(s.PeersIgnored))
	for _, vol := range []string{"db", "blobs"} {
		if v, ok := s.Volumes[vol]; ok {
			b.Gauge("offgrid_disk_free_bytes", "Free space on the volume.", float64(v.Free), "volume", vol)
			if v.Total > 0 {
				b.Gauge("offgrid_disk_free_ratio", "Free fraction of the volume.", float64(v.Free)/float64(v.Total), "volume", vol)
			}
		}
	}
	if s.BlobsPresent {
		b.Gauge("offgrid_blob_files", "Attachment files stored.", float64(s.BlobFiles))
		b.Gauge("offgrid_blob_bytes", "Bytes of attachment files stored.", float64(s.BlobBytes))
	}
	b.Gauge("offgrid_process_goroutines", "Goroutines in the process serving these metrics.", float64(s.Process.Goroutines))
	b.Gauge("offgrid_process_heap_bytes", "Heap in use by the process serving these metrics.", float64(s.Process.HeapBytes))
	if s.Process.RSSBytes > 0 {
		b.Gauge("offgrid_process_resident_bytes", "Resident memory of the process serving these metrics (not of other node processes).", float64(s.Process.RSSBytes))
	}
	if s.Process.Uptime > 0 {
		b.Gauge("offgrid_process_uptime_seconds", "How long the process serving these metrics has run.", s.Process.Uptime.Seconds())
	}
	for _, a := range Evaluate(s, t) {
		b.Gauge("offgrid_alert_active", "1 while the alert's condition holds. See docs/runbook.md.", boolf(a.Active), "alert", a.Name, "severity", a.Severity)
	}
	b.Gauge("offgrid_telemetry_dropped_series", "Series left out because a label broke the rules (should be 0).", float64(len(b.Problems())))
	return b.Render(), b.Problems()
}

func boolf(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func goVersion() string {
	v := strings.TrimPrefix(runtime.Version(), "go")
	if !verRe.MatchString(v) {
		return "unknown"
	}
	return v
}

// Readiness says whether the node can do its job right now, as short codes (never text).
func Readiness(s *Snapshot) (ready bool, failing []string) {
	if !s.StoreOK {
		return false, []string{"store_" + s.StoreErrClass}
	}
	switch {
	case s.Stats.SchemaVersion < s.Stats.LatestSchema:
		failing = append(failing, "schema_old")
	case s.Stats.SchemaVersion > s.Stats.LatestSchema:
		failing = append(failing, "schema_newer")
	}
	if s.Stats.LastPos-s.Stats.AppliedPos > 100 {
		failing = append(failing, "projection_behind")
	}
	if v, ok := s.Volumes["db"]; ok && v.Free < blobstore.DefaultReserve {
		failing = append(failing, "disk_full")
	}
	return len(failing) == 0, failing
}

func (a AlertState) String() string {
	state := "ok"
	if a.Active {
		state = "FIRING"
	}
	if a.Detail != "" {
		return fmt.Sprintf("%-24s %-6s %s", a.Name, state, a.Detail)
	}
	return fmt.Sprintf("%-24s %-6s", a.Name, state)
}
