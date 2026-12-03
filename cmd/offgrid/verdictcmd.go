package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"offgrid/internal/soak"
)

const verdictHelp = `offgrid sync verdict -db A.db -db B.db [-ledger FILE]... [-stats FILE]... [-pprof-dir DIR]... [-allow-short] [-verify=false]

  The last step of a chaos soak, run once everything is stopped and a final sync has been done. It fails (exit 1) if:
    - the replicas do not hold the same state (same number of ops and the same task-view hash),
    - any task title in a -ledger file (one acknowledged write per line) is missing from any replica,
    - a database fails its own integrity check (hash chain, signatures, view versus replay; skip with -verify=false),
    - a -stats file shows memory or goroutine growth (or is too short to judge),
    - hourly goroutine snapshots in a -pprof-dir show growth.
  -allow-short is for a rehearsal: a run too short to judge is not a failure. A real soak never uses it.
  Exit 0 only if every check passed.`

func cmdSyncVerdict(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(stdout, verdictHelp)
		return 0
	}
	fs := flag.NewFlagSet("sync verdict", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dbs, ledgers, stats, pprofs listFlag
	fs.Var(&dbs, "db", "a replica's database file (give two or more)")
	fs.Var(&ledgers, "ledger", "a file of acknowledged task titles, one per line (repeatable)")
	fs.Var(&stats, "stats", "a sample file from `sync serve|run -stats` (repeatable)")
	fs.Var(&pprofs, "pprof-dir", "a folder of goroutine-*.txt snapshots (repeatable)")
	short := fs.Bool("allow-short", false, "a run too short to judge is not a failure (rehearsals only)")
	verify := fs.Bool("verify", true, "run the full integrity check on each database")
	minDur := fs.Duration("min-duration", soak.DefaultLimits.MinDuration, "shortest run that gets a verdict")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *minDur <= 0 {
		fmt.Fprintln(stderr, "error: -min-duration must be positive")
		return 2
	}
	lim := soak.DefaultLimits
	lim.MinDuration = *minDur
	if *minDur < time.Minute {
		lim.MinSamples = 3 // a rehearsal. The slow-climb trend stays off for runs shorter than MinDriftWindow: a line
		// through the first minutes of cache filling, extrapolated to a day, always looks like a leak (Day 51).
	}
	rep, err := soak.Verdict(context.Background(), soak.VerdictInput{DBs: dbs, Ledgers: ledgers, Stats: stats, PprofDirs: pprofs, Limits: lim, AllowShort: *short, Verify: *verify})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, rep.Format())
	if rep.Failed {
		return 1
	}
	return 0
}
