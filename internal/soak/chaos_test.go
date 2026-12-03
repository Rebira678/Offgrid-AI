package soak

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Day 58 rehearsal bug: chaos.sh was given its target as an argument, so "pkill -f" matched the script itself
// and it paused or killed itself on the first fault. These tests run the real script against a stand-in process.

func needTools(t *testing.T) {
	t.Helper()
	for _, c := range []string{"bash", "pgrep", "sleep"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skipf("no %s", c)
		}
	}
}

// startTarget runs `sleep` under a unique command-line name, so the script's pattern matches only it.
func startTarget(t *testing.T, name string) *exec.Cmd {
	t.Helper()
	c := exec.Command("bash", "-c", "exec -a "+name+" sleep 120")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	time.Sleep(200 * time.Millisecond)
	return c
}

func runChaos(t *testing.T, env []string, dur string, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	c := exec.Command("bash", append([]string{filepath.Join("..", "..", "scripts", "real-device", "chaos.sh"), dur}, args...)...)
	abs, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "real-device", "chaos.sh"))
	c.Args[1] = abs
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func TestChaosKillsTheTargetAndSurvives(t *testing.T) {
	needTools(t)
	target := startTarget(t, "chaos-test-target-kill")
	done := make(chan error, 1)
	go func() { done <- target.Wait() }()
	out, err := runChaos(t, []string{"TARGET=chaos-test-target-kill", "ACTIONS=restart", "MIN_GAP=1", "MAX_GAP=1", "SEED=1"}, "4s")
	if err != nil || !strings.Contains(out, "chaos finished") || !strings.Contains(out, "kill -9") {
		t.Fatalf("the script did not run to the end (it may have killed itself): %v\n%s", err, out)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("the target was not killed:\n%s", out)
	}
	if ws, ok := target.ProcessState.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the target did not die of SIGKILL: %v", target.ProcessState)
	}
}

func TestChaosPausesAndAlwaysContinuesTheTarget(t *testing.T) {
	needTools(t)
	target := startTarget(t, "chaos-test-target-pause")
	state := func() string {
		b, _ := os.ReadFile("/proc/" + itoa(target.Process.Pid) + "/stat")
		f := strings.Fields(string(b))
		if len(f) < 3 {
			return "?"
		}
		return f[2]
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	sawStopped := make(chan bool, 1)
	go func() {
		for i := 0; i < 80; i++ {
			if state() == "T" {
				sawStopped <- true
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		sawStopped <- false
	}()
	out, err := runChaos(t, []string{"TARGET=chaos-test-target-pause", "ACTIONS=pause", "MIN_GAP=1", "MAX_GAP=1", "PAUSE_MIN=2", "PAUSE_MAX=2", "SEED=1"}, "5s")
	if err != nil || !strings.Contains(out, "chaos finished") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !<-sawStopped {
		t.Fatalf("the target was never stopped:\n%s", out)
	}
	if s := state(); s == "T" || s == "?" {
		t.Fatalf("the target was left stopped after chaos ended (state %s):\n%s", s, out)
	}
}

func TestChaosRefusesATargetGivenAsAnArgument(t *testing.T) {
	needTools(t)
	out, err := runChaos(t, nil, "1s", "offgrid sync")
	if err == nil || !strings.Contains(out, "TARGET") {
		t.Fatalf("an argument was accepted: %v\n%s", err, out)
	}
}

func TestChaosDryRunTouchesNothing(t *testing.T) {
	needTools(t)
	target := startTarget(t, "chaos-test-target-dry")
	out, err := runChaos(t, []string{"TARGET=chaos-test-target-dry", "DRYRUN=1", "ACTIONS=pause,restart,wifi,clock", "MIN_GAP=5", "MAX_GAP=30", "SEED=2"}, "10m")
	if err != nil || !strings.Contains(out, "dry-run=1") || !strings.Contains(out, "chaos finished") {
		t.Fatalf("%v\n%s", err, out)
	}
	if target.ProcessState != nil {
		t.Fatalf("a dry run killed the target")
	}
	if err := target.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("a dry run killed the target: %v", err)
	}
	for _, a := range []string{"pause", "kill -9", "network off", "clock moves"} {
		if !strings.Contains(out, a) {
			t.Errorf("the schedule never used %q:\n%s", a, out)
		}
	}
}

func TestChaosRejectsBadSettings(t *testing.T) {
	needTools(t)
	for name, env := range map[string][]string{
		"unknown action":   {"ACTIONS=explode"},
		"mixed bad action": {"ACTIONS=pause,bogus"},
		"gaps inverted":    {"MIN_GAP=50", "MAX_GAP=5"},
		"zero gap":         {"MIN_GAP=0", "MAX_GAP=5"},
		"pause inverted":   {"PAUSE_MIN=50", "PAUSE_MAX=5"},
		"zero pause":       {"PAUSE_MIN=0", "PAUSE_MAX=5"},
	} {
		if out, err := runChaos(t, env, "10s"); err == nil {
			t.Errorf("%s accepted:\n%s", name, out)
		}
	}
	for _, badDur := range []string{"tomorrow", "0s", "0m", "-5s", "10d", "10"} {
		if out, err := runChaos(t, nil, badDur); err == nil {
			t.Errorf("bad duration %q was accepted:\n%s", badDur, out)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// A pattern that matches the script's own command line must not make it pause or kill itself.
func TestChaosNeverTargetsItself(t *testing.T) {
	needTools(t)
	out, err := runChaos(t, []string{"TARGET=real-device/chaos.sh", "ACTIONS=restart,pause", "PAUSE_MIN=1", "PAUSE_MAX=1", "MIN_GAP=1", "MAX_GAP=1"}, "4s")
	if err != nil || !strings.Contains(out, "chaos finished") {
		t.Fatalf("the script was hit by its own fault: %v\n%s", err, out)
	}
}

func TestChaosNoMatchAndSignalTrapRestoresPausedTarget(t *testing.T) {
	needTools(t)

	// 1. Pattern matching zero processes must not abort under set -euo pipefail.
	out, err := runChaos(t, []string{"TARGET=no-such-offgrid-proc-xyz-999", "ACTIONS=restart", "MIN_GAP=1", "MAX_GAP=1"}, "3s")
	if err != nil || !strings.Contains(out, "nothing matched") || !strings.Contains(out, "chaos finished") {
		t.Fatalf("unmatched target failed:\nerr=%v\n%s", err, out)
	}

	// 2. Compound duration dry-run works cleanly.
	if out, err := runChaos(t, []string{"DRYRUN=1", "MIN_GAP=1", "MAX_GAP=5"}, "1m2s"); err != nil || !strings.Contains(out, "chaos finished") {
		t.Fatalf("compound duration dry-run failed: %v\n%s", err, out)
	}

	// 3. Killing chaos.sh with SIGTERM mid-pause must trigger trap restore and SIGCONT the target.
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	target := startTarget(t, "chaos-test-trap-restore")
	state := func() string {
		b, _ := os.ReadFile("/proc/" + itoa(target.Process.Pid) + "/stat")
		f := strings.Fields(string(b))
		if len(f) < 3 {
			return "?"
		}
		return f[2]
	}
	abs, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "real-device", "chaos.sh"))
	dir := t.TempDir()
	c := exec.Command("bash", abs, "30s")
	c.Dir = dir
	c.Env = append(os.Environ(), "TARGET=chaos-test-trap-restore", "ACTIONS=pause", "MIN_GAP=1", "MAX_GAP=1", "PAUSE_MIN=20", "PAUSE_MAX=20")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()

	paused := false
	for i := 0; i < 80; i++ {
		if state() == "T" {
			paused = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !paused {
		t.Fatal("target did not enter stopped state T")
	}
	if err := c.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = c.Wait()

	resumed := false
	for i := 0; i < 40; i++ {
		if s := state(); s != "T" && s != "?" {
			resumed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !resumed {
		t.Fatalf("trap did not resume stopped target on SIGTERM (state=%s)", state())
	}
}

func TestSoakScriptRejectsBadUsageAndInvalidDurations(t *testing.T) {
	abs, err := filepath.Abs(filepath.Join("..", "..", "scripts", "real-device", "soak.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", abs).CombinedOutput(); err != nil {
		t.Fatalf("soak.sh syntax error: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{},
		{"bogus"},
		{"node"},
		{"node", "a.db"},
		{"laptop", "a.db", "key"},
		{"node", "a.db", "key", "0s"},
		{"node", "a.db", "key", "tomorrow"},
		{"laptop", "a.db", "key", "http://127.0.0.1:1", "-5s"},
	} {
		if out, err := exec.Command("bash", append([]string{abs}, args...)...).CombinedOutput(); err == nil {
			t.Errorf("soak.sh %v unexpectedly succeeded:\n%s", args, out)
		}
	}
}
