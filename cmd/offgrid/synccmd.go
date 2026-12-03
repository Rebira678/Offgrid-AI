package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"offgrid/internal/netfault"
	"offgrid/internal/store/sqlstore"
	"offgrid/internal/syncer"
	"offgrid/internal/telemetry"
)

const syncHelp = `offgrid sync exchanges tasks with another replica over HTTP.

  offgrid sync serve   -db FILE [-create] [-require-signed] [-addr 127.0.0.1:7878] [-key-file FILE] [-window 5m] [-max-drift 1h]
  offgrid sync once    -db FILE [-create] [-require-signed] -peer URL [-key-file FILE] [-batch N] [-max-drift 1h]
  offgrid sync run     -db FILE [-create] -peer URL [-every 2s] [-for D] ...    keep syncing; survives the network going away
  offgrid sync summary -db FILE
  offgrid sync enroll  -peer URL -invite LINK -label NAME   join a membership with a one-time invite (on the new device; needs its own key)
  offgrid sync verdict -db A -db B [-ledger F]  the end of a chaos soak: replicas equal, no lost writes, integrity (see offgrid sync verdict -h)
  offgrid sync stats   FILE                                  judge a soak: did memory or goroutines grow? (serve and run write FILE with -stats FILE)

once and run take the -fault-* flags (see "offgrid fault"), so the connection can
be broken on purpose: start with -fault-file F, then "offgrid fault set -file F partition".

A database file that does not exist is an error, so a mistyped path cannot make a replica; add -create to start a new one.

Both replicas need the same key: -key-file FILE, or $OFFGRID_SYNC_KEY
(at least 16 bytes; make one with: openssl rand -hex 32).
That shared key is DEPRECATED: it says "one of us", not which device. Make a
device key with "offgrid identity init" so every op is signed; per-device TLS
replaces the shared key on Day 40. Every sync command warns until then.

Every request is HMAC-SHA256 signed. A request whose timestamp is further than
-window from this computer's clock is refused (replay defense).

sync never sends anything beyond -peer. It is designed for links that go away:
re-running it after a break brings both replicas into step.`

func cmdSync(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stderr, syncHelp)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	switch args[0] {
	case "serve":
		return cmdSyncServe(args[1:], stdout, stderr)
	case "once":
		return cmdSyncOnce(args[1:], stdout, stderr)
	case "run":
		return cmdSyncRun(args[1:], stdout, stderr)
	case "summary":
		return cmdSyncSummary(args[1:], stdout, stderr)
	case "stats":
		return cmdSyncStats(args[1:], stdout, stderr)
	case "enroll":
		return cmdSyncEnroll(args[1:], stdout, stderr)
	case "verdict":
		return cmdSyncVerdict(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "error: unknown sync command %q (serve, once, run, summary, stats, verdict or enroll)\n", args[0])
	return 2
}

// openSyncStoreExisting is openSyncStore for a command that only looks
// (sync summary): it refuses a missing database instead of creating one.
func openSyncStoreExisting(ctx context.Context, db string) (*sqlstore.Store, error) {
	if db == "" {
		db = os.Getenv("OFFGRID_DB")
	}
	if db == "" {
		return nil, errors.New("-db FILE is required (or set $OFFGRID_DB)")
	}
	return openExistingStore(ctx, db, sqlstore.Options{})
}

// openSyncStore opens the database for a command that may start a replica
// (serve, once, run). A missing file is refused with ErrNoDatabase unless create
// is set: joining a replica fixes its node ID for good, so it has to be a
// decision, not the result of a mistyped path (found on real hardware on Day 32:
// -db desktop.md for desktop.db made a second, empty replica without a word).
// With create, a file that is not there yet is announced on stderr.
func openSyncStore(ctx context.Context, stderr io.Writer, db string, maxDrift time.Duration, create bool, explicitRequireSigned *bool, allowUnsigned bool) (*sqlstore.Store, error) {
	if db == "" {
		db = os.Getenv("OFFGRID_DB")
	}
	if db == "" {
		return nil, errors.New("-db FILE is required (or set $OFFGRID_DB)")
	}
	opt, err := withDeviceSigner(sqlstore.Options{NodeID: nodeFromEnv(), MaxDrift: maxDrift})
	if err != nil {
		return nil, err
	}
	if allowUnsigned || os.Getenv("OFFGRID_ALLOW_UNSIGNED") == "1" {
		opt.RequireSigned = false
	} else if explicitRequireSigned != nil {
		opt.RequireSigned = *explicitRequireSigned
		if *explicitRequireSigned && opt.Signer == nil {
			return nil, errors.New("-require-signed needs a device key, and there is none. Make one with: offgrid identity init")
		}
	} else {
		// Day 37: signed sync by default if this device has a key loaded
		if opt.Signer != nil {
			opt.RequireSigned = true
		} else {
			opt.RequireSigned = false
			fmt.Fprintln(stderr, "warning: no device key, so the ops this replica writes are NOT signed and peers cannot tell who wrote them. Make one with: offgrid identity init")
		}
	}
	if !create {
		opt.MustExist = true
		return sqlstore.Open(ctx, db, opt)
	}
	if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "creating a NEW replica at %s (it gets its own node ID, and keeps it)\n", db)
	}
	return sqlstore.Open(ctx, db, opt)
}

// requireSignedHelp is the -require-signed flag's text, shared by the three commands.
const requireSignedHelp = "refuse ops that carry no signature (needs a device key; a replica that must receive unsigned legacy history leaves it off)"

// createHelp is the -create flag's text, shared by the three commands.
const createHelp = "start a NEW replica if the database file does not exist (without it, a missing file is an error, so a mistyped path cannot make one)"

// newSyncServer is the HTTP server `sync serve` runs, with every phase bounded.
// Day 32: it had read limits but no WriteTimeout or IdleTimeout, so a peer that
// stopped reading (WiFi dropped mid-response, a laptop put to sleep) held its
// connection and goroutine open until the operating system gave up, which for an
// idle keep-alive connection is never. On a small node that adds up over a week.
func newSyncServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      2 * time.Minute, // the largest batch, over a slow link
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func requirePositive(stderr io.Writer, flagName string, d time.Duration) bool {
	if d <= 0 {
		fmt.Fprintf(stderr, "error: %s must be positive\n", flagName)
		return false
	}
	return true
}

func cmdSyncServe(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cmdSyncServeContext(ctx, args, stdout, stderr)
}

func cmdSyncServeContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", "", dbHelp)
	addr := fs.String("addr", "127.0.0.1:7878", "address to listen on")
	enrollAddr := fs.String("enroll-addr", "", "also listen here for enrollment (TLS, no client certificate); only for a node that has a membership")
	keyFile := fs.String("key-file", "", "file holding the shared key (default: $OFFGRID_SYNC_KEY); not used once a membership exists")
	window := fs.Duration("window", syncer.DefaultWindow, "how far a request's time may differ from this clock")
	maxDrift := fs.Duration("max-drift", 0, "refuse ops stamped further ahead than this (default 1h)")
	create := fs.Bool("create", false, createHelp)
	requireSigned := fs.Bool("require-signed", false, requireSignedHelp)
	allowUnsigned := fs.Bool("allow-unsigned", false, "allow syncing unsigned ops from peers with legacy databases (default: false)")
	stats := addStatsFlags(fs)
	node := addNodeFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	stopNode, ncode := node.start(stderr, "sync serve")
	if ncode != 0 {
		return ncode
	}
	defer stopNode()
	if !requirePositive(stderr, "-window", *window) {
		return 2
	}
	var explicitRequireSigned *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "require-signed" {
			explicitRequireSigned = requireSigned
		}
	})
	st, err := openSyncStore(ctx, stderr, *db, *maxDrift, *create, explicitRequireSigned, *allowUnsigned)
	if err != nil {
		if code, ok := noDatabaseExitHint(stderr, err, syncCreateHint); ok {
			return code
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer st.Close()
	mutual := hasMembership(ctx, st)
	var key []byte
	if mutual {
		if *keyFile != "" {
			fmt.Fprintln(stderr, "note: this group has a membership, so the shared key is not used.")
		}
	} else {
		if *enrollAddr != "" {
			fmt.Fprintln(stderr, "error: -enroll-addr needs a membership: found one first (offgrid store found)")
			return 2
		}
		var kerr error
		if key, kerr = syncer.LoadKey(*keyFile); kerr != nil {
			fmt.Fprintln(stderr, "error:", kerr)
			return 2
		}
		warnSharedKey(stderr)
	}
	stopStats, err := stats.start(ctx, stderr, "serve", st, nil)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer stopStats()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if mutual {
		return serveMutual(ctx, st, ln, *enrollAddr, *window, stdout, stderr)
	}
	if host, _, _ := net.SplitHostPort(ln.Addr().String()); !net.ParseIP(host).IsLoopback() {
		fmt.Fprintln(stderr, "warning: listening beyond this computer. Requests are signed but NOT encrypted; use a trusted network or TLS.")
	}
	var devID string
	if st.Signer() != nil {
		devID = st.Signer().ID()
	}
	srv := newSyncServer(syncer.Handler(st, syncer.ServerOptions{
		Key:      key,
		Window:   *window,
		DeviceID: devID,
		Log:      log.New(stderr, "sync: ", log.LstdFlags),
	}))
	// Scripts and tests read this line to learn the port when -addr ends in :0.
	fmt.Fprintf(stdout, "offgrid sync: node %s serving on http://%s\n", st.NodeID(), ln.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
		fmt.Fprintln(stdout, "offgrid sync: stopped")
		return 0
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return 0
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
}

func cmdSyncOnce(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync once", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", "", dbHelp)
	peer := fs.String("peer", "", "base URL of the other replica, e.g. https://192.168.1.5:7878")
	peerDevice := fs.String("peer-device", "", "with https: pin the server to this device ID (needed for a first sync, before this replica knows the membership)")
	keyFile := fs.String("key-file", "", "file holding the shared key (default: $OFFGRID_SYNC_KEY)")
	batch := fs.Int("batch", syncer.DefaultBatch, "ops per request")
	maxDrift := fs.Duration("max-drift", 0, "refuse ops stamped further ahead than this (default 1h)")
	create := fs.Bool("create", false, createHelp)
	requireSigned := fs.Bool("require-signed", false, requireSignedHelp)
	allowUnsigned := fs.Bool("allow-unsigned", false, "allow syncing unsigned ops from peers with legacy databases (default: false)")
	timeout := fs.Duration("timeout", 2*time.Minute, "give up after this long")
	faults := addFaultFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *peer == "" {
		fmt.Fprintln(stderr, "error: -peer URL is required")
		return 2
	}
	if !requirePositive(stderr, "-timeout", *timeout) {
		return 2
	}
	mutual := strings.HasPrefix(*peer, "https://")
	var key []byte
	if !mutual {
		var kerr error
		if key, kerr = syncer.LoadKey(*keyFile); kerr != nil {
			fmt.Fprintln(stderr, "error:", kerr)
			return 2
		}
		warnSharedKey(stderr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	var explicitRequireSigned *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "require-signed" {
			explicitRequireSigned = requireSigned
		}
	})
	st, err := openSyncStore(ctx, stderr, *db, *maxDrift, *create, explicitRequireSigned, *allowUnsigned)
	if err != nil {
		if code, ok := noDatabaseExitHint(stderr, err, syncCreateHint); ok {
			return code
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer st.Close()
	if refuseHMACInAMembership(ctx, st, *peer, stderr) {
		return 1
	}
	var devID string
	if st.Signer() != nil {
		devID = st.Signer().ID()
	}
	cl := &syncer.Client{Peer: *peer, Key: key, Node: st.NodeID(), Batch: *batch, DeviceID: devID}
	if mutual {
		if err := configureMutual(cl, st, *peerDevice); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}
	ftr, fdesc, ferr := faults.build()
	if ferr != nil {
		fmt.Fprintln(stderr, "error:", ferr)
		return 2
	}
	if ftr != nil {
		cl.HTTP = &http.Client{Transport: ftr, Timeout: 30 * time.Second}
		fmt.Fprintf(stdout, "FAULT INJECTION ON (simulated, not your real network): %s\n", fdesc)
	}
	rec := syncRecorder(*db, *peer)
	rep, err := cl.Once(ctx, st)
	_ = rec.Record(telemetry.Round{Pulled: rep.Pulled, Pushed: rep.Pushed, Duration: rep.Duration, Err: err})
	rec.Flush()
	if err != nil {
		fmt.Fprintf(stderr, "sync with %s failed: %v\n", *peer, err)
		if rep.Pulled+rep.Pushed > 0 {
			fmt.Fprintf(stderr, "(before it stopped: pulled %d, pushed %d; those are kept)\n", rep.Pulled, rep.Pushed)
		}
		return 1
	}
	hash, herr := st.StateHash(ctx)
	fmt.Fprintf(stdout, "synced with %s: pulled %d, pushed %d (%d requests, %s)\n", rep.Peer, rep.Pulled, rep.Pushed, rep.Requests, rep.Duration.Round(time.Millisecond))
	printBlobReport(stdout, stderr, rep)
	if herr != nil {
		// The hash is what two machines compare to see that they converged: never print an empty one.
		fmt.Fprintf(stderr, "error: the sync finished, but the state hash could not be computed: %v\n", herr)
		return 1
	}
	if rep.Rebuilt {
		fmt.Fprintln(stdout, "an older edit arrived: the task view was rebuilt in timestamp order")
	}
	fmt.Fprintf(stdout, "state hash: %s\n", hash)
	return 0
}

func cmdSyncSummary(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync summary", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", "", dbHelp)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx := context.Background()
	st, err := openSyncStoreExisting(ctx, *db)
	if err != nil {
		if code, ok := noDatabaseExit(stderr, err); ok {
			return code
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer st.Close()
	sum, err := st.Summary(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	hash, herr := st.StateHash(ctx)
	if herr != nil {
		fmt.Fprintf(stderr, "error: the state hash could not be computed: %v\n", herr)
		return 1
	}
	fmt.Fprintf(stdout, "node:        %s\n", st.NodeID())
	nodes := make([]string, 0, len(sum))
	for n := range sum {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		fmt.Fprintf(stdout, "holds:       %s up to op %d\n", n, sum[n])
	}
	if len(nodes) == 0 {
		fmt.Fprintln(stdout, "holds:       nothing yet")
	}
	fmt.Fprintf(stdout, "state hash:  %s\n", hash)
	return 0
}

// cmdSyncRun keeps a replica in step with a peer: one round every -every. A
// round that cannot reach the peer is reported and tried again; nothing is lost
// meanwhile, because the ops are in the log and the next round sends whatever
// is missing.
func cmdSyncRun(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cmdSyncRunContext(ctx, args, stdout, stderr)
}

func cmdSyncRunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", "", dbHelp)
	peer := fs.String("peer", "", "base URL of the other replica, e.g. https://192.168.1.5:7878")
	peerDevice := fs.String("peer-device", "", "with https: pin the server to this device ID (needed for a first sync, before this replica knows the membership)")
	keyFile := fs.String("key-file", "", "file holding the shared key (default: $OFFGRID_SYNC_KEY)")
	batch := fs.Int("batch", syncer.DefaultBatch, "ops per request")
	maxDrift := fs.Duration("max-drift", 0, "refuse ops stamped further ahead than this (default 1h)")
	create := fs.Bool("create", false, createHelp)
	requireSigned := fs.Bool("require-signed", false, requireSignedHelp)
	allowUnsigned := fs.Bool("allow-unsigned", false, "allow syncing unsigned ops from peers with legacy databases (default: false)")
	every := fs.Duration("every", 2*time.Second, "time between rounds")
	roundTimeout := fs.Duration("round-timeout", 10*time.Second, "give up on one round after this long")
	backoffMax := fs.Duration("backoff-max", 30*time.Second, "after failed rounds, wait longer each time, up to this long (a success starts over)")
	forDur := fs.Duration("for", 0, "stop after this long (default: until Ctrl-C)")
	name := fs.String("name", "", "label for each line (default: this replica's node ID)")
	faults := addFaultFlags(fs)
	stats := addStatsFlags(fs)
	node := addNodeFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	stopNode, ncode := node.start(stderr, "sync run")
	if ncode != 0 {
		return ncode
	}
	defer stopNode()
	if *peer == "" {
		fmt.Fprintln(stderr, "error: -peer URL is required")
		return 2
	}
	if !requirePositive(stderr, "-every", *every) || !requirePositive(stderr, "-round-timeout", *roundTimeout) || !requirePositive(stderr, "-backoff-max", *backoffMax) {
		return 2
	}
	mutual := strings.HasPrefix(*peer, "https://")
	var key []byte
	if !mutual {
		var kerr error
		if key, kerr = syncer.LoadKey(*keyFile); kerr != nil {
			fmt.Fprintln(stderr, "error:", kerr)
			return 2
		}
		warnSharedKey(stderr)
	}
	if *forDur > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *forDur)
		defer cancel()
	}
	var explicitRequireSigned *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "require-signed" {
			explicitRequireSigned = requireSigned
		}
	})
	st, err := openSyncStore(ctx, stderr, *db, *maxDrift, *create, explicitRequireSigned, *allowUnsigned)
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(stdout, "stopped")
			return 0
		}
		if code, ok := noDatabaseExitHint(stderr, err, syncCreateHint); ok {
			return code
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer st.Close()
	var wk work
	stopStats, err := stats.start(ctx, stderr, "run", st, &wk)
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(stdout, "stopped")
			return 0
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer stopStats()
	label := *name
	if label == "" {
		label = st.NodeID()
	}
	if refuseHMACInAMembership(ctx, st, *peer, stderr) {
		return 1
	}
	var devID string
	if st.Signer() != nil {
		devID = st.Signer().ID()
	}
	cl := &syncer.Client{Peer: *peer, Key: key, Node: st.NodeID(), Batch: *batch, DeviceID: devID}
	if mutual {
		if err := configureMutual(cl, st, *peerDevice); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}
	ftr, fdesc, ferr := faults.build()
	if ferr != nil {
		fmt.Fprintln(stderr, "error:", ferr)
		return 2
	}
	if ftr != nil {
		cl.HTTP = &http.Client{Transport: ftr}
		fmt.Fprintf(stdout, "FAULT INJECTION ON (simulated, not your real network): %s\n", fdesc)
	}
	fmt.Fprintf(stdout, "%s: syncing with %s every %s\n", label, *peer, *every)

	line := func(format string, a ...any) {
		fmt.Fprintf(stdout, "%s  %s: %s\n", time.Now().Format("15:04:05"), label, fmt.Sprintf(format, a...))
	}
	last := ""
	bo := &syncer.Backoff{Min: *every, Max: *backoffMax}
	rec := syncRecorder(*db, *peer)
	defer rec.Flush()
	for {
		rctx, cancel := context.WithTimeout(ctx, *roundTimeout)
		rep, err := cl.Once(rctx, st)
		cancel()
		if ctx.Err() == nil {
			_ = rec.Record(telemetry.Round{Pulled: rep.Pulled, Pushed: rep.Pushed, Duration: rep.Duration, Err: err})
			wk.rounds.Add(1)
			if err != nil {
				wk.failures.Add(1)
			}
		}
		hash, herr := st.StateHash(ctx)
		short := hash
		if len(short) > 12 {
			short = short[:12]
		}
		if herr != nil && ctx.Err() == nil {
			short = "UNAVAILABLE (" + herr.Error() + ")" // never a blank that could look equal to another blank
		}
		var msg string
		switch {
		case ctx.Err() != nil:
			line("stopped")
			return 0
		case err != nil && errors.Is(err, netfault.ErrPartitioned):
			msg = "OFFLINE (network off); edits are kept and will be sent when it is back. state " + short
		case err != nil:
			msg = fmt.Sprintf("sync failed: %v. state %s", err, short)
		case rep.Pulled+rep.Pushed > 0:
			msg = fmt.Sprintf("SYNCED: pulled %d, pushed %d. state %s", rep.Pulled, rep.Pushed, short)
		default:
			msg = "in step. state " + short
		}
		// Wait a round's time after a good round, longer and longer after failed ones. A simulated partition
		// (-fault) is not a real failure to back off from.
		wait := *every
		switch {
		case err == nil || errors.Is(err, netfault.ErrPartitioned):
			bo.Reset()
		default:
			if wait = bo.Next(err); wait > *every {
				msg += fmt.Sprintf(" Next try in %s.", roundWait(wait))
			}
		}
		// Say it when something changed; stay quiet while nothing does.
		if msg != last {
			line("%s", msg)
			last = msg
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			line("stopped")
			return 0
		case <-timer.C:
		}
	}
}

// roundWait shows a wait without false precision: to 0.1 s above a second, to the millisecond below it.
func roundWait(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(100 * time.Millisecond)
	}
	return d.Round(time.Millisecond)
}

// printBlobReport says what the attachment pass did, and why anything was not moved.
func printBlobReport(stdout, stderr io.Writer, rep syncer.Report) {
	b := rep.Blobs
	if b.Pulled+b.Pushed > 0 {
		fmt.Fprintf(stdout, "files: fetched %d, sent %d (%s received, %s sent, %d resumed)\n", b.Pulled, b.Pushed, mb(b.PulledBytes), mb(b.PushedBytes), b.Resumed)
	}
	for _, r := range b.Refused {
		fmt.Fprintf(stderr, "files not moved: %s\n", r)
	}
	if b.Corrupt > 0 {
		fmt.Fprintf(stderr, "files not moved: %d arrived damaged and were thrown away; they will be asked for again\n", b.Corrupt)
	}
	if rep.BlobErr != nil {
		fmt.Fprintf(stderr, "files: %v (tasks are synced; the files are retried next round)\n", rep.BlobErr)
	}
}

// syncRecorder keeps the peer's status file next to the database, for `metrics` and `health`. With no database
// file (memory only) there is nowhere to put it and the recorder does nothing.
func syncRecorder(db, peer string) *telemetry.SyncRecorder {
	if db == "" {
		db = os.Getenv("OFFGRID_DB")
	}
	if db == "" {
		return &telemetry.SyncRecorder{Dir: "", Peer: peer, Disabled: true}
	}
	return &telemetry.SyncRecorder{Dir: telemetry.SyncDir(db), Peer: peer}
}
