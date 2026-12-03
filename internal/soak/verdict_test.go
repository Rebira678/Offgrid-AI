package soak

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"offgrid/internal/store/sqlstore"
	"offgrid/internal/task"
)

func mkDB(t *testing.T, path string, titles ...string) {
	t.Helper()
	st, err := sqlstore.Open(context.Background(), path, sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range titles {
		if _, _, err := st.Create(context.Background(), task.NewTask{Title: ti, Priority: task.PriorityLow}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

func cp(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func wf(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func find(r VerdictReport, sub string) *Check {
	for i := range r.Checks {
		if strings.Contains(r.Checks[i].Name, sub) {
			return &r.Checks[i]
		}
	}
	return nil
}

// A matched pair with a full ledger passes every check.
func TestVerdictPassesOnAConvergedPairWithNoLostWrites(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "soak 1", "soak 2", "soak 3")
	cp(t, a, b)
	led := wf(t, d, "a.ledger", "soak 1\nsoak 2\nsoak 3\n")
	r, err := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}, Ledgers: []string{led}, Verify: true})
	if err != nil || r.Failed {
		t.Fatalf("%v\n%s", err, r.Format())
	}
	if find(r, "state hash") == nil || find(r, "no lost writes") == nil || find(r, "integrity") == nil || !strings.Contains(r.Format(), "SOAK PASSED") {
		t.Fatalf("a check did not run:\n%s", r.Format())
	}
}

func TestVerdictFailsWhenReplicasDiffer(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "soak 1", "soak 2")
	mkDB(t, b, "soak 1") // a different replica with fewer ops
	r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}})
	c := find(r, "state hash")
	if c == nil || c.OK || !r.Failed || !strings.Contains(c.Detail, "differ") {
		t.Fatalf("%s", r.Format())
	}
}

func TestVerdictFailsOnALostAcknowledgedWrite(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "soak 1", "soak 2")
	cp(t, a, b)
	led := wf(t, d, "l", "soak 1\nsoak 2\nsoak 3 was acknowledged but is gone\n")
	r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}, Ledgers: []string{led}})
	if !r.Failed {
		t.Fatalf("a lost write passed:\n%s", r.Format())
	}
	for _, c := range r.Checks {
		if strings.Contains(c.Name, "no lost writes") && (c.OK || !strings.Contains(c.Detail, "1 of 3") || !strings.Contains(c.Detail, "MISSING")) {
			t.Fatalf("%+v", c)
		}
	}
}

// A ledger with nothing in it proves nothing, and must not pass.
func TestVerdictFailsOnAnEmptyLedger(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "x")
	cp(t, a, b)
	r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}, Ledgers: []string{wf(t, d, "l", "\n\n")}})
	if !r.Failed {
		t.Fatalf("%s", r.Format())
	}
}

func TestVerdictNeedsTwoReplicasAndReadableFiles(t *testing.T) {
	if _, err := Verdict(context.Background(), VerdictInput{DBs: []string{"only-one.db"}}); err == nil {
		t.Fatal("one replica accepted")
	}
	d := t.TempDir()
	a := filepath.Join(d, "a.db")
	mkDB(t, a, "x")
	r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, filepath.Join(d, "missing.db")}})
	if !r.Failed {
		t.Fatalf("a missing replica passed:\n%s", r.Format())
	}
	r, _ = Verdict(context.Background(), VerdictInput{DBs: []string{a, a}, Ledgers: []string{filepath.Join(d, "nope")}})
	if !r.Failed {
		t.Fatalf("a missing ledger passed:\n%s", r.Format())
	}
}

func TestVerdictFailsOnATamperedLog(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "soak 1", "soak 2", "soak 3")
	cp(t, a, b)
	// Edit a recorded op in b behind the store's back.
	if err := tamper(b); err != nil {
		t.Fatal(err)
	}
	r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}, Verify: true})
	c := find(r, "integrity b.db")
	if c == nil || c.OK {
		t.Fatalf("tampering not caught:\n%s", r.Format())
	}
	if c := find(r, "integrity a.db"); c == nil || !c.OK {
		t.Fatalf("the untouched copy failed:\n%s", r.Format())
	}
}

func TestVerdictJudgesSampleFiles(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "x")
	cp(t, a, b)
	good := wf(t, d, "good.stats", series(200, flat(12), flat64(30000)))
	leak := wf(t, d, "leak.stats", series(200, func(i int) int { return 12 + i/4 }, flat64(30000)))
	in := VerdictInput{DBs: []string{a, b}, Stats: []string{good}, Limits: Limits{WarmUp: 0.1, MaxGoroutineGrowth: 5, MaxRSSGrowthPct: 20, MinSamples: 20, MinDuration: time.Minute}}
	if r, _ := Verdict(context.Background(), in); r.Failed {
		t.Fatalf("a flat run failed:\n%s", r.Format())
	}
	in.Stats = []string{leak}
	if r, _ := Verdict(context.Background(), in); !r.Failed {
		t.Fatalf("a goroutine leak passed")
	}
	// Too short is a failure for a real soak, and tolerated for a rehearsal.
	short := wf(t, d, "short.stats", series(5, flat(12), flat64(30000)))
	in.Stats = []string{short}
	if r, _ := Verdict(context.Background(), in); !r.Failed {
		t.Fatal("a 50-second run passed as a soak")
	}
	in.AllowShort = true
	if r, _ := Verdict(context.Background(), in); r.Failed {
		t.Fatal("a rehearsal was failed for being short")
	}
}

func prof(n int) string {
	return fmt.Sprintf("goroutine profile: total %d\n%d @ 0x1\n", n, n)
}

func TestVerdictJudgesHourlyPprofSnapshots(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	mkDB(t, a, "x")
	cp(t, a, b)
	mk := func(name string, g func(i int) int, n int) string {
		dir := filepath.Join(d, name)
		os.MkdirAll(dir, 0o755)
		for i := 0; i < n; i++ {
			wf(t, dir, fmt.Sprintf("goroutine-%03d.txt", i), prof(g(i)))
		}
		return dir
	}
	run := func(dir string, short bool) VerdictReport {
		r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b}, PprofDirs: []string{dir}, Limits: DefaultLimits, AllowShort: short})
		return r
	}
	if r := run(mk("flat", func(int) int { return 14 }, 72), false); r.Failed {
		t.Fatalf("flat:\n%s", r.Format())
	}
	if r := run(mk("noisy", func(i int) int { return 14 + i%3 }, 72), false); r.Failed {
		t.Fatalf("noise within the limit failed:\n%s", r.Format())
	}
	r := run(mk("leak", func(i int) int { return 14 + i/6 }, 72), false)
	if !r.Failed || !strings.Contains(r.Checks[len(r.Checks)-1].Detail, "grew by") {
		t.Fatalf("a leak of 12 goroutines in 72 h passed:\n%s", r.Format())
	}
	if r := run(mk("few", func(int) int { return 14 }, 3), false); !r.Failed {
		t.Fatal("three snapshots passed as a 72-hour soak")
	}
	if r := run(mk("few2", func(int) int { return 14 }, 3), true); r.Failed {
		t.Fatal("rehearsal failed for too few snapshots")
	}

	// High WarmUp on minimum 4 snapshots must not panic on steady[len-3:].
	hiWarm := Limits{WarmUp: 0.5, MaxGoroutineGrowth: 5}
	if r, err := Verdict(context.Background(), VerdictInput{
		DBs:       []string{a, b},
		PprofDirs: []string{mk("four", func(int) int { return 10 }, 4)},
		Limits:    hiWarm,
	}); err != nil || r.Failed {
		t.Fatalf("high WarmUp on 4 snapshots failed: %v\n%s", err, r.Format())
	}

	// Three converged replicas pass; one diverged replica in three fails.
	c := filepath.Join(d, "c.db")
	cp(t, a, c)
	if r, err := Verdict(context.Background(), VerdictInput{DBs: []string{a, b, c}}); err != nil || r.Failed {
		t.Fatalf("3 converged replicas failed: %v\n%s", err, r.Format())
	}
	mkDB(t, c, "extra-only-on-c")
	if r, _ := Verdict(context.Background(), VerdictInput{DBs: []string{a, b, c}}); !r.Failed {
		t.Fatalf("3rd diverged replica passed:\n%s", r.Format())
	}
}

