package telemetry

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Thresholds are the numbers behind the alerts. The defaults are for a small site; every one can be changed.
type Thresholds struct {
	SyncStalledAfter time.Duration // no successful round with a peer for this long
	QueueStaleAfter  time.Duration // a job has been ready to run, and not claimed, for this long
	QueueMaxQueued   int           // or this many jobs are waiting
	ClockSkew        time.Duration // the log has ops stamped this far ahead of the clock
	DiskFreeRatio    float64       // the data volume has less than this fraction free ...
	DiskFreeBytes    uint64        // ... or less than this many bytes
	BlobFreeBytes    uint64        // the attachment volume has less than this free (uploads stop at 64 MiB)
}

// DefaultThresholds returns the defaults.
func DefaultThresholds() Thresholds {
	return Thresholds{SyncStalledAfter: 15 * time.Minute, QueueStaleAfter: 15 * time.Minute, QueueMaxQueued: 1000,
		ClockSkew: 5 * time.Minute, DiskFreeRatio: 0.10, DiskFreeBytes: 256 << 20, BlobFreeBytes: 160 << 20}
}

// EarliestSaneClock is the earliest date a working clock can show. A board with no battery clock starts at 1970
// (or at whatever it last saved); before this date, every edit would be stamped from the past.
var EarliestSaneClock = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Alert is one condition worth a person's attention. The runbook has one section per alert, headed by its Name.
type Alert struct {
	Name     string
	Severity string // warning or critical
	Summary  string
	check    func(s *Snapshot, t Thresholds) (active bool, detail string)
}

// Runbook is where the alert is explained.
func (a Alert) Runbook() string { return "docs/runbook.md#" + a.Name }

// AlertState is an alert's current state.
type AlertState struct {
	Alert
	Active bool
	Detail string // numbers and a peer label only
}

// Alerts is the whole table, in the order they are shown.
var Alerts = []Alert{
	{"sync_stalled", "warning", "No successful sync with a peer for too long", func(s *Snapshot, t Thresholds) (bool, string) {
		var bad []string
		for _, p := range s.Peers {
			ref, what := p.LastOK, "since the last success"
			if ref.IsZero() {
				ref, what = p.FirstSeen, "since the first attempt (never succeeded)"
			}
			if age := s.Now.Sub(ref); age > t.SyncStalledAfter {
				bad = append(bad, fmt.Sprintf("%s: %s %s, last error %s", p.Peer, dur(age), what, p.LastClass))
			}
		}
		return len(bad) > 0, strings.Join(bad, "; ")
	}},
	{"queue_backed_up", "warning", "Jobs are ready to run and nothing is taking them", func(s *Snapshot, t Thresholds) (bool, string) {
		if !s.QueueKnown {
			return false, ""
		}
		switch {
		case s.Queue.Queued > 0 && s.QueueReadyAge > t.QueueStaleAfter:
			return true, fmt.Sprintf("%d queued, the oldest ready job has waited %s", s.Queue.Queued, dur(s.QueueReadyAge))
		case s.Queue.Queued >= t.QueueMaxQueued:
			return true, fmt.Sprintf("%d jobs queued (limit %d)", s.Queue.Queued, t.QueueMaxQueued)
		}
		return false, ""
	}},
	{"queue_dead_jobs", "warning", "Jobs gave up after their last retry", func(s *Snapshot, t Thresholds) (bool, string) {
		if s.QueueKnown && s.Queue.Dead > 0 {
			return true, fmt.Sprintf("%d dead job(s)", s.Queue.Dead)
		}
		return false, ""
	}},
	{"clock_skew", "critical", "The log has ops stamped in the future of this clock", func(s *Snapshot, t Thresholds) (bool, string) {
		if !s.StoreOK || s.Stats.Newest.IsZero() {
			return false, ""
		}
		if ahead := s.Stats.Newest.Sub(s.Now); ahead > t.ClockSkew {
			return true, fmt.Sprintf("the newest op is %s ahead of this clock", dur(ahead))
		}
		return false, ""
	}},
	{"battery_clock_missing", "critical", "The clock shows a date before this software existed", func(s *Snapshot, t Thresholds) (bool, string) {
		if s.Now.Before(EarliestSaneClock) {
			return true, fmt.Sprintf("the clock says %s", s.Now.UTC().Format("2006-01-02"))
		}
		return false, ""
	}},
	{"disk_nearly_full", "critical", "The data volume is nearly full", func(s *Snapshot, t Thresholds) (bool, string) {
		v, ok := s.Volumes["db"]
		if !ok || v.Total == 0 {
			return false, ""
		}
		ratio := float64(v.Free) / float64(v.Total)
		if ratio < t.DiskFreeRatio || v.Free < t.DiskFreeBytes {
			return true, fmt.Sprintf("%s free (%.0f%%)", bytesStr(v.Free), ratio*100)
		}
		return false, ""
	}},
	{"blob_store_nearly_full", "warning", "Attachments are about to be refused for lack of space", func(s *Snapshot, t Thresholds) (bool, string) {
		v, ok := s.Volumes["blobs"]
		if !ok || !s.BlobsPresent {
			return false, ""
		}
		if v.Free < t.BlobFreeBytes {
			return true, fmt.Sprintf("%s free; new attachments are refused below 64 MiB", bytesStr(v.Free))
		}
		return false, ""
	}},
	{"store_unreadable", "critical", "The database cannot be read", func(s *Snapshot, t Thresholds) (bool, string) {
		if !s.StoreOK {
			return true, "read-only open failed (" + s.StoreErrClass + ")"
		}
		return false, ""
	}},
}

func init() {
	for _, a := range Alerts {
		alertNames[a.Name] = true
	}
}

// Evaluate checks every alert against a snapshot.
func Evaluate(s *Snapshot, t Thresholds) []AlertState {
	out := make([]AlertState, 0, len(Alerts))
	for _, a := range Alerts {
		on, d := a.check(s, t)
		out = append(out, AlertState{Alert: a, Active: on, Detail: d})
	}
	return out
}

func dur(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%.0f days", d.Hours()/24)
	case d >= time.Hour:
		return fmt.Sprintf("%.1f hours", d.Hours())
	case d >= time.Minute:
		return fmt.Sprintf("%.0f minutes", d.Minutes())
	}
	return fmt.Sprintf("%.0f seconds", d.Seconds())
}

func bytesStr(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KiB", n>>10)
}

// RulesYAML writes a Prometheus rule file with one rule per alert. The rules only watch the node's own
// offgrid_alert_active gauge, so the thresholds live in one place (here) and not also in PromQL.
func RulesYAML() string {
	names := make([]string, 0, len(Alerts))
	byName := map[string]Alert{}
	for _, a := range Alerts {
		names = append(names, a.Name)
		byName[a.Name] = a
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("# Generated by `offgrid metrics rules`. Do not edit: change internal/telemetry/alerts.go and regenerate.\n")
	sb.WriteString("# The node evaluates its own thresholds and exposes offgrid_alert_active{alert=\"...\"}; these rules only page on it.\n")
	sb.WriteString("groups:\n  - name: offgrid\n    rules:\n")
	for _, n := range names {
		a := byName[n]
		fmt.Fprintf(&sb, "      - alert: Offgrid_%s\n        expr: offgrid_alert_active{alert=%q} == 1\n        for: 5m\n        labels:\n          severity: %s\n        annotations:\n          summary: %q\n          runbook: %q\n",
			n, n, a.Severity, a.Summary, a.Runbook())
	}
	return sb.String()
}
