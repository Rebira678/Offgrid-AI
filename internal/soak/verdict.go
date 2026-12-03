package soak

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"offgrid/internal/store/sqlstore"
)

// Day 58: the final verdict of a chaos soak. The sample files say whether memory and goroutines grew; this says
// whether the DATA came through: every replica holds the same state, every write a device was told succeeded is
// on every replica, and each database passes its own integrity check. Any one failing fails the soak.

// VerdictInput says what to judge. All databases must be quiet (nothing writing or syncing).
type VerdictInput struct {
	DBs        []string // two or more replicas, after a last sync
	Ledgers    []string // files with one acknowledged task title per line
	Stats      []string // sample files written by `sync serve|run -stats`
	PprofDirs  []string // folders of goroutine-*.txt snapshots (hourly)
	Limits     Limits
	AllowShort bool // a rehearsal: a run too short for a verdict is not a failure
	Verify     bool // run the store's full verification on each database (opens it read-write)
}

// Check is one line of the verdict.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// VerdictReport is the result.
type VerdictReport struct {
	Checks []Check
	Failed bool
}

func (r *VerdictReport) add(name string, ok bool, format string, a ...any) {
	r.Checks = append(r.Checks, Check{name, ok, fmt.Sprintf(format, a...)})
	if !ok {
		r.Failed = true
	}
}

// Format prints one line per check and the overall result.
func (r VerdictReport) Format() string {
	var sb strings.Builder
	for _, c := range r.Checks {
		mark := "PASS"
		if !c.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(&sb, "%s  %-28s %s\n", mark, c.Name, c.Detail)
	}
	if r.Failed {
		sb.WriteString("\nSOAK FAILED\n")
	} else {
		sb.WriteString("\nSOAK PASSED (every check above)\n")
	}
	return sb.String()
}

// Verdict runs every check it was given material for. With no database it fails: a verdict about nothing is not a pass.
func Verdict(ctx context.Context, in VerdictInput) (VerdictReport, error) {
	var rep VerdictReport
	if len(in.DBs) < 2 {
		return rep, fmt.Errorf("soak: a verdict needs at least two replicas to compare, got %d", len(in.DBs))
	}
	type snap struct {
		path   string
		ops    int
		hash   string
		titles map[string]bool
	}
	var snaps []snap
	for _, p := range in.DBs {
		st, err := sqlstore.ReadStatsFile(ctx, p)
		if err != nil {
			rep.add("open "+filepath.Base(p), false, "%v", err)
			continue
		}
		titles, err := taskTitles(ctx, p)
		if err != nil {
			rep.add("read tasks "+filepath.Base(p), false, "%v", err)
			continue
		}
		snaps = append(snaps, snap{p, st.Ops, st.StateHash, titles})
	}
	if len(snaps) == len(in.DBs) {
		same, detail := true, ""
		for _, s := range snaps {
			detail += fmt.Sprintf("%s: %d ops, hash %.12s; ", filepath.Base(s.path), s.ops, s.hash)
			if s.ops != snaps[0].ops || s.hash != snaps[0].hash || s.hash == "" {
				same = false
			}
		}
		if !same {
			detail += "-- replicas differ: sync once more and re-run; if they still differ after that, it is a bug, keep both files"
		}
		rep.add("state hash identical", same, "%s", strings.TrimSuffix(detail, "; "))
	}
	// Every acknowledged write is on every replica.
	for _, lp := range in.Ledgers {
		want, err := readLines(lp)
		if err != nil {
			rep.add("ledger "+filepath.Base(lp), false, "%v", err)
			continue
		}
		for _, s := range snaps {
			var missing []string
			for _, t := range want {
				if !s.titles[t] {
					missing = append(missing, t)
				}
			}
			detail := fmt.Sprintf("%d acknowledged, all present", len(want))
			if len(missing) > 0 {
				sort.Strings(missing)
				shown := missing
				if len(shown) > 5 {
					shown = shown[:5]
				}
				detail = fmt.Sprintf("%d of %d acknowledged writes are MISSING (e.g. %s)", len(missing), len(want), strings.Join(shown, ", "))
			}
			rep.add(fmt.Sprintf("no lost writes %s in %s", filepath.Base(lp), filepath.Base(s.path)), len(missing) == 0 && len(want) > 0, "%s", orNone(detail, len(want)))
		}
	}
	if in.Verify {
		for _, p := range in.DBs {
			ok, d := verifyDB(ctx, p)
			rep.add("integrity "+filepath.Base(p), ok, "%s", d)
		}
	}
	for _, sp := range in.Stats {
		f, err := os.Open(sp)
		if err != nil {
			rep.add("samples "+filepath.Base(sp), false, "%v", err)
			continue
		}
		r, err := Summarize(f, in.Limits)
		f.Close()
		if err != nil {
			rep.add("samples "+filepath.Base(sp), false, "%v", err)
			continue
		}
		ok := r.Verdict == "PASS" || (in.AllowShort && r.Verdict == "TOO SHORT")
		d := fmt.Sprintf("%s: %d samples over %s, goroutines %d->%d, rss %d->%d KB", r.Verdict, r.Samples, r.Duration.Round(1e9), r.GoroutinesSteady, r.GoroutinesEnd, r.RSSSteadyKB, r.RSSEndKB)
		if len(r.Problems) > 0 {
			d += " -- " + strings.Join(r.Problems, "; ")
		}
		rep.add("memory and goroutines "+filepath.Base(sp), ok, "%s", d)
	}
	for _, dir := range in.PprofDirs {
		ok, d := pprofGrowth(dir, in.Limits, in.AllowShort)
		rep.add("pprof goroutines "+filepath.Base(dir), ok, "%s", d)
	}
	return rep, nil
}

func orNone(detail string, n int) string {
	if n == 0 {
		return "the ledger is empty: no write was acknowledged, so nothing was tested"
	}
	return detail
}

func readLines(p string) ([]string, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			out = append(out, l)
		}
	}
	return out, sc.Err()
}

func taskTitles(ctx context.Context, path string) (map[string]bool, error) {
	db, err := sqlstore.OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT title FROM tasks WHERE deleted = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out[t] = true
	}
	return out, rows.Err()
}

func verifyDB(ctx context.Context, path string) (bool, string) {
	st, err := sqlstore.Open(ctx, path, sqlstore.Options{SkipUpgradeBackup: true})
	if err != nil {
		return false, err.Error()
	}
	defer st.Close()
	r, err := st.Verify(ctx)
	if err != nil {
		return false, err.Error()
	}
	if r.LiveHash != r.ReplayHash {
		return false, "the task view differs from a replay of the log"
	}
	return true, fmt.Sprintf("%d ops: chain, signatures and view agree", r.Ops)
}

var profRe = regexp.MustCompile(`goroutine profile: total (\d+)`)

// pprofGrowth reads goroutine-*.txt files (the output of /debug/pprof/goroutine?debug=1), oldest first by name.
func pprofGrowth(dir string, lim Limits, allowShort bool) (bool, string) {
	files, _ := filepath.Glob(filepath.Join(dir, "goroutine-*.txt"))
	sort.Strings(files)
	var counts []int
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if m := profRe.FindStringSubmatch(string(b)); m != nil {
			n, _ := strconv.Atoi(m[1])
			counts = append(counts, n)
		}
	}
	if len(counts) < 4 {
		return allowShort, fmt.Sprintf("only %d snapshot(s) with a count: not enough to judge (hourly snapshots over 72 h give 72)", len(counts))
	}
	// The baseline is the early steady level (after warm-up), the end is the median of the last three snapshots
	// (one burst at the very end is not a leak). A slow climb shows as the gap between the two.
	skip := int(float64(len(counts)) * lim.WarmUp)
	if skip < 0 {
		skip = 0
	}
	steady := counts
	if len(counts)-skip >= 3 {
		steady = counts[skip:]
	}
	q := append([]int(nil), steady[:len(steady)/4+1]...)
	sort.Ints(q)
	base := q[len(q)/2]
	tail := append([]int(nil), steady[len(steady)-3:]...)
	sort.Ints(tail)
	end := tail[1]
	grew := end - base
	d := fmt.Sprintf("%d snapshots, early steady level %d, end %d", len(counts), base, end)
	if grew > lim.MaxGoroutineGrowth {
		return false, d + fmt.Sprintf(" -- grew by %d (limit %d)", grew, lim.MaxGoroutineGrowth)
	}
	return true, d
}
