package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"offgrid/internal/governor"
	"offgrid/internal/telemetry"
	"offgrid/internal/web"
)

const metricsHelp = `offgrid metrics: numbers about this node, in Prometheus text format. Nothing leaves this machine.

  offgrid metrics serve [-db FILE] [-addr 127.0.0.1:9464] [-pprof 127.0.0.1:6060]
        Serve /metrics, /healthz and /readyz on this machine only. The profiler, if asked for, listens on its
        own separate port.
  offgrid metrics print [-db FILE]     Print the metrics once (what a scrape would return).
  offgrid metrics slo   [-db FILE]     Print the numbers behind each service level, and every alert's state.
  offgrid metrics rules                Print the Prometheus alert rules (deploy/prometheus/offgrid-alerts.yml).

  offgrid health [-db FILE] [-stalled-after 15m] [-json]
        Exit 0 if no alert is firing, 1 if one is, 2 on a usage error. Each firing alert names its section in
        docs/runbook.md.

Tasks' text is never in a metric, and a label can only take a value from a short fixed list (or a peer's host:port,
at most 16 peers). See docs/runbook.md.`

// metricsDisk replaces the free-space probe; nil means the real one. Tests set it so they do not depend on how full
// the disk of the machine running them is.
var metricsDisk func(dir string) (free, total uint64, err error)

type metricsFlags struct {
	db, queue, syncDir *string
	th                 telemetry.Thresholds
}

func (m *metricsFlags) bind(fs *flag.FlagSet) {
	m.th = telemetry.DefaultThresholds()
	m.db = fs.String("db", os.Getenv("OFFGRID_DB"), dbHelp)
	m.queue = fs.String("queue", "", "the queue file (default: $OFFGRID_QUEUE, or queue.db next to the database)")
	m.syncDir = fs.String("sync-dir", "", "where `sync run` leaves its status files (default: DB.sync)")
	fs.DurationVar(&m.th.SyncStalledAfter, "stalled-after", m.th.SyncStalledAfter, "alert when no sync round has succeeded for this long")
	fs.DurationVar(&m.th.QueueStaleAfter, "queue-stale-after", m.th.QueueStaleAfter, "alert when a ready job has waited this long")
	fs.DurationVar(&m.th.ClockSkew, "clock-skew", m.th.ClockSkew, "alert when the log is this far ahead of the clock")
}

func (m *metricsFlags) config(stderr io.Writer) (telemetry.Config, bool) {
	if *m.db == "" {
		fmt.Fprintln(stderr, "error: no database: use -db FILE or set OFFGRID_DB")
		return telemetry.Config{}, false
	}
	q := queuePath(*m.queue)
	if q == "" {
		q = filepath.Join(filepath.Dir(*m.db), "queue.db")
	}
	return telemetry.Config{DB: *m.db, Queue: q, SyncDir: *m.syncDir, Version: version, Thresholds: m.th, Started: time.Now(), Disk: metricsDisk}, true
}

func cmdMetrics(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, metricsHelp)
		return 0
	}
	switch args[0] {
	case "rules":
		fmt.Fprint(stdout, telemetry.RulesYAML())
		return 0
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return metricsServe(ctx, args[1:], stdout, stderr)
	case "print", "slo":
		fs := flag.NewFlagSet("metrics "+args[0], flag.ContinueOnError)
		fs.SetOutput(stderr)
		var m metricsFlags
		m.bind(fs)
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		cfg, ok := m.config(stderr)
		if !ok {
			return 2
		}
		s := telemetry.Collect(context.Background(), cfg)
		if args[0] == "print" {
			text, _ := telemetry.Metrics(s, m.th)
			fmt.Fprint(stdout, text)
			return 0
		}
		printSLO(stdout, s, m.th)
		return 0
	}
	fmt.Fprintf(stderr, "metrics: unknown command %q\n\n%s\n", args[0], metricsHelp)
	return 2
}

func metricsServe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("metrics serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var m metricsFlags
	m.bind(fs)
	addr := fs.String("addr", "127.0.0.1:9464", "address to listen on (this machine only)")
	pp := fs.String("pprof", "", "also serve the Go profiler on this separate address (this machine only; off by default)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := web.RequireLoopback(*addr); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", strings.Replace(err.Error(), "the dashboard has", "the metrics endpoint has", 1))
		return 2
	}
	if *pp != "" && *pp == *addr && !strings.HasSuffix(*pp, ":0") {
		fmt.Fprintln(stderr, "error: -pprof must be a different address from -addr (the profiler never shares a port with metrics)")
		return 2
	}
	cfg, ok := m.config(stderr)
	if !ok {
		return 2
	}
	var prof *governor.Pprof
	if *pp != "" {
		p, err := governor.ServePprof(*pp)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		prof = p
		defer prof.Close()
		fmt.Fprintf(stdout, "offgrid metrics: profiler on http://%s/debug/pprof/ (this machine only)\n", prof.Addr)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	srv := &http.Server{Handler: telemetry.Handler(&telemetry.Collector{C: cfg}), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8 << 10}
	fmt.Fprintf(stdout, "offgrid metrics: http://%s/metrics (also /healthz, /readyz; this machine only; Ctrl-C to stop)\n", ln.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func cmdHealth(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var m metricsFlags
	m.bind(fs)
	asJSON := fs.Bool("json", false, "print one JSON object")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, ok := m.config(stderr)
	if !ok {
		return 2
	}
	s := telemetry.Collect(context.Background(), cfg)
	as := telemetry.Evaluate(s, m.th)
	bad := 0
	for _, a := range as {
		if a.Active {
			bad++
		}
	}
	if *asJSON {
		fmt.Fprint(stdout, `{"ok":`, bad == 0, `,"firing":[`)
		first := true
		for _, a := range as {
			if a.Active {
				if !first {
					fmt.Fprint(stdout, ",")
				}
				first = false
				fmt.Fprintf(stdout, `{"alert":%q,"severity":%q,"detail":%q,"runbook":%q}`, a.Name, a.Severity, a.Detail, a.Runbook())
			}
		}
		fmt.Fprintln(stdout, "]}")
	} else if bad == 0 {
		fmt.Fprintln(stdout, "ok: no alert is firing")
	} else {
		for _, a := range as {
			if a.Active {
				fmt.Fprintf(stdout, "FIRING %s (%s): %s\n  -> %s\n", a.Name, a.Severity, a.Detail, a.Runbook())
			}
		}
	}
	if bad > 0 {
		return 1
	}
	return 0
}

// printSLO lists each service level in docs/product-spec.md with the metric that shows it, or says that none can.
func printSLO(w io.Writer, s *telemetry.Snapshot, th telemetry.Thresholds) {
	fmt.Fprintf(w, "Service levels (docs/product-spec.md), as this node sees them at %s\n\n", s.Now.UTC().Format(time.RFC3339))
	if !s.StoreOK {
		fmt.Fprintf(w, "  The database could not be read (%s). Nothing below can be measured.\n\n", s.StoreErrClass)
	} else {
		st := s.Stats
		fmt.Fprintf(w, "  Convergence    ops %d, state fingerprint %s   (offgrid_store_ops, offgrid_store_state_fingerprint; equal on two nodes with equal ops = they agree)\n", st.Ops, short12(st.StateHash))
		fmt.Fprintf(w, "  Upgrades       schema %d of %d                  (offgrid_store_schema_version, offgrid_store_latest_schema_version)\n", st.SchemaVersion, st.LatestSchema)
		fmt.Fprintf(w, "  Projection     %d op(s) behind                  (offgrid_store_projection_lag_ops)\n", st.LastPos-st.AppliedPos)
	}
	if len(s.Peers) == 0 {
		fmt.Fprintln(w, "  Catching up    no peer has synced from this machine yet   (offgrid_sync_*; written by `sync run` and `sync once`)")
	}
	for _, p := range s.Peers {
		ref := p.LastOK
		if ref.IsZero() {
			ref = p.FirstSeen
		}
		fmt.Fprintf(w, "  Catching up    %s: last success %s ago, last round %d ms, %d failure(s) in a row, last error class %s\n",
			p.Peer, s.Now.Sub(ref).Round(time.Second), p.LastRoundMS, p.Failures, p.LastClass)
	}
	if s.Process.RSSBytes > 0 {
		fmt.Fprintf(w, "  Memory         this process %d MiB resident  (offgrid_process_resident_bytes; only the process serving metrics, not other node processes)\n", s.Process.RSSBytes>>20)
	}
	fmt.Fprintln(w, "  Not measurable at run time: Durability (crash tests), Offline use (flow tests), Joining (a trial), Integrity (`store verify`).")
	fmt.Fprintln(w, "\nAlerts")
	for _, a := range telemetry.Evaluate(s, th) {
		fmt.Fprintf(w, "  %s\n", a)
	}
}

func short12(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	if h == "" {
		return "n/a"
	}
	return h
}
