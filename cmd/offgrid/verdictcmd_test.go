package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSyncVerdictCLI(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	for _, p := range []string{a, b} {
		if code, _, e := runCLI(t, "", "exec", "-db", p, `{"intent":"create_task","title":"soak 1"}`); code != 0 {
			t.Fatal(e)
		}
	}
	led := filepath.Join(d, "led")
	os.WriteFile(led, []byte("soak 1\n"), 0o600)
	// Two separately created replicas hold the same op content but are different replicas: they differ.
	code, out, _ := runCLI(t, "", "sync", "verdict", "-db", a, "-db", b, "-ledger", led)
	if code != 1 || !strings.Contains(out, "SOAK FAILED") || !strings.Contains(out, "differ") {
		t.Fatalf("%d\n%s", code, out)
	}
	// A real sync makes them equal, and then the verdict passes.
	key := filepath.Join(d, "key")
	os.WriteFile(key, []byte("0123456789abcdef0123456789abcdef"), 0o600)
	ctxServe := serveDB(t, a, key)
	if code, _, e := runCLI(t, "", "sync", "once", "-db", b, "-peer", ctxServe, "-key-file", key); code != 0 {
		t.Fatal(e)
	}
	code, out, _ = runCLI(t, "", "sync", "verdict", "-db", a, "-db", b, "-ledger", led)
	if code != 0 || !strings.Contains(out, "SOAK PASSED") {
		t.Fatalf("%d\n%s", code, out)
	}
	os.WriteFile(led, []byte("soak 1\nsoak 2\n"), 0o600)
	if code, out, _ = runCLI(t, "", "sync", "verdict", "-db", a, "-db", b, "-ledger", led); code != 1 || !strings.Contains(out, "MISSING") {
		t.Fatalf("%d\n%s", code, out)
	}
	if code, _, _ := runCLI(t, "", "sync", "verdict", "-db", a); code != 2 {
		t.Fatalf("one replica should be a usage error, got %d", code)
	}
}

// serveDB runs `sync serve` on db until the test ends and returns its URL.
func serveDB(t *testing.T, db, key string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var out, errb lockedBuf
	done := make(chan int, 1)
	go func() {
		done <- cmdSyncServeContext(ctx, []string{"-db", db, "-addr", "127.0.0.1:0", "-key-file", key}, &out, &errb)
	}()
	t.Cleanup(func() { cancel(); <-done })
	for i := 0; i < 200; i++ {
		time.Sleep(25 * time.Millisecond)
		if m := regexp.MustCompile(`serving on (http://\S+)`).FindStringSubmatch(out.String()); m != nil {
			return m[1]
		}
	}
	t.Fatalf("server did not start: %s", errb.String())
	return ""
}

// A rehearsal that is only minutes long, with memory still filling its caches, must not be failed on a
// 24-hour extrapolation of that climb. (Found on the first rehearsal: 18 samples, "RSS climbing 4112% a day".)
func TestShortRehearsalIsNotFailedOnATrend(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	d := t.TempDir()
	a, b := filepath.Join(d, "a.db"), filepath.Join(d, "b.db")
	for _, p := range []string{a, b} {
		runCLI(t, "", "exec", "-db", p, `{"intent":"create_task","title":"x"}`)
	}
	os.WriteFile(filepath.Join(d, "k"), []byte("0123456789abcdef0123456789abcdef"), 0o600)
	u := serveDB(t, a, filepath.Join(d, "k"))
	if code, _, e := runCLI(t, "", "sync", "once", "-db", b, "-peer", u, "-key-file", filepath.Join(d, "k")); code != 0 {
		t.Fatal(e)
	}
	var sb strings.Builder
	t0 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 19; i++ {
		fmt.Fprintf(&sb, `{"at":%q,"role":"run","goroutines":9,"heap_inuse":1,"rss_kb":%d}`+"\n", t0.Add(time.Duration(i)*10*time.Second).Format(time.RFC3339), 18000+i*250)
	}
	st := filepath.Join(d, "s.stats")
	os.WriteFile(st, []byte(sb.String()), 0o600)
	code, out, _ := runCLI(t, "", "sync", "verdict", "-db", a, "-db", b, "-stats", st, "-allow-short", "-min-duration", "10s", "-verify=false")
	if code != 0 {
		t.Fatalf("%d\n%s", code, out)
	}
}

func TestSyncVerdictCLIHelpAndUsageErrors(t *testing.T) {
	for _, helpArgs := range [][]string{
		{"sync", "verdict", "-h"},
		{"sync", "verdict", "--help"},
		{"sync", "verdict", "help"},
		{"sync", "verdict", "-db", "a.db", "-h"},
	} {
		code, out, errOut := runCLI(t, "", helpArgs...)
		if code != 0 || !strings.Contains(out+errOut, "sync verdict") {
			t.Errorf("%v: code=%d out=%q err=%q", helpArgs, code, out, errOut)
		}
	}

	for _, badArgs := range [][]string{
		{"sync", "verdict", "-db", "a.db", "b.db"},
		{"sync", "verdict", "-min-duration", "0"},
		{"sync", "verdict", "-min-duration", "-5s"},
		{"sync", "verdict", "-unknown"},
	} {
		if code, _, _ := runCLI(t, "", badArgs...); code != 2 {
			t.Errorf("%v: exited %d, want 2", badArgs, code)
		}
	}

	_, out, errOut := runCLI(t, "", "sync", "-h")
	if !strings.Contains(out+errOut, "sync verdict") {
		t.Fatalf("sync help missing sync verdict:\n%s%s", out, errOut)
	}

	// Zero DBs -> exit 2.
	if code, _, _ := runCLI(t, "", "sync", "verdict"); code != 2 {
		t.Fatalf("zero DBs exited %d, want 2", code)
	}

	// Equal op counts with differing task titles -> exit 1 (SOAK FAILED).
	d := t.TempDir()
	d1, d2 := filepath.Join(d, "d1.db"), filepath.Join(d, "d2.db")
	runCLI(t, "", "exec", "-db", d1, `{"intent":"create_task","title":"one"}`)
	runCLI(t, "", "exec", "-db", d2, `{"intent":"create_task","title":"two"}`)
	if code, out, _ := runCLI(t, "", "sync", "verdict", "-db", d1, "-db", d2); code != 1 || !strings.Contains(out, "SOAK FAILED") {
		t.Fatalf("divergent equal-op DBs: code=%d\n%s", code, out)
	}

	// Missing DB file -> exit 1 (SOAK FAILED).
	if code, out, _ := runCLI(t, "", "sync", "verdict", "-db", d1, "-db", filepath.Join(d, "nope.db")); code != 1 || !strings.Contains(out, "SOAK FAILED") {
		t.Fatalf("missing DB: code=%d\n%s", code, out)
	}

	// Missing stats or short pprof dir without -allow-short -> exit 1.
	b, _ := os.ReadFile(d1)
	d1Copy := filepath.Join(d, "d1copy.db")
	os.WriteFile(d1Copy, b, 0o600)
	if code, out, _ := runCLI(t, "", "sync", "verdict", "-db", d1, "-db", d1Copy, "-stats", filepath.Join(d, "missing.stats")); code != 1 || !strings.Contains(out, "SOAK FAILED") {
		t.Fatalf("missing stats: code=%d\n%s", code, out)
	}
	pprofDir := filepath.Join(d, "pprof")
	os.MkdirAll(pprofDir, 0o755)
	for i := 0; i < 6; i++ {
		os.WriteFile(filepath.Join(pprofDir, fmt.Sprintf("goroutine-%03d.txt", i)), []byte(fmt.Sprintf("goroutine profile: total %d\n", 10+i*4)), 0o600)
	}
	if code, out, _ := runCLI(t, "", "sync", "verdict", "-db", d1, "-db", d1Copy, "-pprof-dir", pprofDir); code != 1 || !strings.Contains(out, "grew by") {
		t.Fatalf("leaking pprof dir: code=%d\n%s", code, out)
	}
}
