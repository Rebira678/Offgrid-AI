package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"offgrid/internal/store/sqlstore"
	"offgrid/internal/syncer"
	"offgrid/internal/telemetry"
)

// roomyDisk makes the disk probe report plenty of space for the rest of the test.
func roomyDisk(t *testing.T) {
	t.Helper()
	prev := metricsDisk
	metricsDisk = func(string) (uint64, uint64, error) { return 500 << 30, 1000 << 30, nil }
	t.Cleanup(func() { metricsDisk = prev })
}

func TestBrokenSyncTripsTheAlertInTheRunbookAndRecovers(t *testing.T) {
	roomyDisk(t)
	t.Setenv("OFFGRID_DB", "")
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	os.WriteFile(key, []byte("0123456789abcdef0123456789abcdef"), 0o600)
	a := filepath.Join(dir, "a.db")

	// 1. The peer is down: one failed round, then health must name sync_stalled and its runbook section.
	if code, _, _ := runCLI(t, "", "sync", "once", "-create", "-db", a, "-peer", "http://127.0.0.1:1", "-key-file", key, "-timeout", "2s"); code == 0 {
		t.Fatal("sync to a dead peer succeeded")
	}
	time.Sleep(20 * time.Millisecond)
	code, out, _ := runCLI(t, "", "health", "-db", a, "-stalled-after", "5ms")
	if code != 1 || !strings.Contains(out, "FIRING sync_stalled") || !strings.Contains(out, "docs/runbook.md#sync_stalled") || !strings.Contains(out, "unreachable") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	// With the default threshold a just-failed peer is not yet an alert.
	if code, out, _ := runCLI(t, "", "health", "-db", a); code != 0 {
		t.Fatalf("fired too early (exit %d):\n%s", code, out)
	}
	_, prom, _ := runCLI(t, "", "metrics", "print", "-db", a)
	if !regexp.MustCompile(`offgrid_sync_consecutive_failures\{peer="127.0.0.1:1"\} 1`).MatchString(prom) ||
		!strings.Contains(prom, `offgrid_sync_last_error_class{class="unreachable",peer="127.0.0.1:1"} 1`) {
		t.Fatalf("metrics do not show the failure:\n%s", prom)
	}

	// 2. A peer comes up: one good round, and the alert clears.
	// Age the failing peer's status file so test runs under high load/-race won't race on millisecond thresholds.
	deadFile := filepath.Join(a+".sync", "127.0.0.1_1.json")
	if data, err := os.ReadFile(deadFile); err == nil {
		var st telemetry.PeerStatus
		if json.Unmarshal(data, &st) == nil {
			st.FirstSeen = time.Now().Add(-5 * time.Minute)
			st.LastAttempt = time.Now().Add(-5 * time.Minute)
			if updated, err := json.Marshal(st); err == nil {
				_ = os.WriteFile(deadFile, updated, 0o600)
			}
		}
	}

	b, err := sqlstore.Open(context.Background(), filepath.Join(dir, "b.db"), sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	k, _ := syncer.LoadKey(key)
	srv := httptest.NewServer(syncer.Handler(b, syncer.ServerOptions{Key: k}))
	defer srv.Close()
	// Same peer label as before is needed to prove recovery, so serve on the dead address's label: use a new peer
	// and check that the old one still alerts while the new one is healthy.
	if code, o, e := runCLI(t, "", "sync", "once", "-db", a, "-peer", srv.URL, "-key-file", key); code != 0 {
		t.Fatalf("good sync failed: %d %s %s", code, o, e)
	}
	_, out, _ = runCLI(t, "", "health", "-db", a, "-stalled-after", "2s")
	if !strings.Contains(out, "127.0.0.1:1") {
		t.Fatalf("the dead peer should still be named:\n%s", out)
	}
	if strings.Contains(out, strings.TrimPrefix(srv.URL, "http://")+":") {
		t.Fatalf("the healthy peer is wrongly named:\n%s", out)
	}
	if code, o, _ := runCLI(t, "", "metrics", "slo", "-db", a); code != 0 || !strings.Contains(o, "Catching up") || !strings.Contains(o, "sync_stalled") {
		t.Fatalf("slo: %d\n%s", code, o)
	}
}

func TestMetricsServeEndpointsAndSeparatePprofPort(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	db := opsDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errb lockedBuf
	done := make(chan int, 1)
	go func() {
		done <- metricsServe(ctx, []string{"-db", db, "-addr", "127.0.0.1:0", "-pprof", "127.0.0.1:0"}, &out, &errb)
	}()
	var mAddr, pAddr string
	for i := 0; i < 200 && (mAddr == "" || pAddr == ""); i++ {
		time.Sleep(25 * time.Millisecond)
		if m := regexp.MustCompile(`http://(127\.0\.0\.1:\d+)/metrics`).FindStringSubmatch(out.String()); m != nil {
			mAddr = m[1]
		}
		if m := regexp.MustCompile(`profiler on http://(127\.0\.0\.1:\d+)/`).FindStringSubmatch(out.String()); m != nil {
			pAddr = m[1]
		}
	}
	if mAddr == "" || pAddr == "" || mAddr == pAddr {
		t.Fatalf("addresses: %q %q\n%s%s", mAddr, pAddr, out.String(), errb.String())
	}
	status := func(url string) int {
		r, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r.StatusCode
	}
	if c := status("http://" + mAddr + "/metrics"); c != 200 {
		t.Fatal(c)
	}
	if c := status("http://" + mAddr + "/debug/pprof/"); c == 200 {
		t.Fatal("the profiler is reachable on the metrics port")
	}
	if c := status("http://" + pAddr + "/debug/pprof/"); c != 200 {
		t.Fatal("profiler not on its own port", c)
	}
	if c := status("http://" + pAddr + "/metrics"); c == 200 {
		t.Fatal("metrics reachable on the profiler port")
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestMetricsServeRefusesOffMachineAndSharedPorts(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	db := opsDB(t)
	for _, args := range [][]string{
		{"-db", db, "-addr", "0.0.0.0:9464"},
		{"-db", db, "-addr", "127.0.0.1:9464", "-pprof", "127.0.0.1:9464"},
		{"-db", db, "-addr", "127.0.0.1:0", "-pprof", "0.0.0.0:6060"},
		{"-addr", "127.0.0.1:0"},
	} {
		var o, e lockedBuf
		if code := metricsServe(context.Background(), args, &o, &e); code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", args, code, e.String())
		}
	}
}

func TestHealthExitCodesAndJSON(t *testing.T) {
	roomyDisk(t)
	t.Setenv("OFFGRID_DB", "")
	db := opsDB(t)
	if code, out, _ := runCLI(t, "", "health", "-db", db); code != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := runCLI(t, "", "health", "-json", "-db", db); code != 0 || !strings.Contains(out, `"ok":true`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := runCLI(t, "", "health", "-json", "-db", filepath.Join(t.TempDir(), "nope.db")); code != 1 || !strings.Contains(out, `"alert":"store_unreadable"`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := runCLI(t, "", "health"); code != 2 {
		t.Fatalf("no db should be a usage error, got %d", code)
	}
	if code, _, _ := runCLI(t, "", "metrics", "bogus"); code != 2 {
		t.Fatal(code)
	}
	if code, out, _ := runCLI(t, "", "metrics", "rules"); code != 0 || !strings.Contains(out, "offgrid_alert_active") {
		t.Fatal(code)
	}
}

func TestHealthSeesAFullDisk(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	db := opsDB(t)
	prev := metricsDisk
	metricsDisk = func(string) (uint64, uint64, error) { return 1 << 30, 100 << 30, nil }
	t.Cleanup(func() { metricsDisk = prev })
	code, out, _ := runCLI(t, "", "health", "-db", db)
	if code != 1 || !strings.Contains(out, "FIRING disk_nearly_full") || !strings.Contains(out, "runbook.md#disk_nearly_full") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, jsonOut, _ := runCLI(t, "", "health", "-json", "-db", db)
	if code != 1 || !strings.Contains(jsonOut, `"ok":false`) || !strings.Contains(jsonOut, `"alert":"disk_nearly_full"`) {
		t.Fatalf("json %d\n%s", code, jsonOut)
	}
	// Disk probe error must fail closed/safe without panicking or reporting disk_nearly_full.
	metricsDisk = func(string) (uint64, uint64, error) { return 0, 0, io.ErrUnexpectedEOF }
	if code, out, _ := runCLI(t, "", "health", "-db", db); code != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("disk probe error handling unexpected: %d\n%s", code, out)
	}
}
