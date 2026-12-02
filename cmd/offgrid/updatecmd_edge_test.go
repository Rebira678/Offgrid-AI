package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestUpdateCLIFlagsHelpAndUsageErrors(t *testing.T) {
	for _, helpArgs := range [][]string{
		{"update"},
		{"update", "help"},
		{"update", "-h"},
		{"update", "--help"},
		{"update", "check", "-h"},
		{"update", "check", "--help"},
	} {
		code, out, errOut := runCLI(t, "", helpArgs...)
		if code != 0 {
			t.Errorf("%v exited %d, want 0 (stderr=%s)", helpArgs, code, errOut)
		}
		if !strings.Contains(out+errOut, "update check") {
			t.Errorf("%v missing usage text: out=%q err=%q", helpArgs, out, errOut)
		}
	}

	for _, badArgs := range [][]string{
		{"update", "download"},
		{"update", "check", "extra"},
		{"update", "check", "-timeout", "0"},
		{"update", "check", "-timeout", "-2s"},
		{"update", "check", "-unknown-flag"},
	} {
		code, _, _ := runCLI(t, "", badArgs...)
		if code != 2 {
			t.Errorf("%v exited %d, want 2", badArgs, code)
		}
	}

	// Main usage text must document `offgrid update check`.
	_, helpOut, _ := runCLI(t, "", "help")
	if !strings.Contains(helpOut, "offgrid update check") {
		t.Fatalf("main help output does not list update command:\n%s", helpOut)
	}
}

func TestUpdateCLIStatusesAndHostilePayloads(t *testing.T) {
	// 1. Current version -> matches main.version (1.0.0-beta.1)
	sCur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v` + version + `","html_url":"https://github.com/o/r"}`))
	}))
	defer sCur.Close()

	code, out, _ := runCLI(t, "", "update", "check", "-url", sCur.URL)
	if code != 0 || !strings.Contains(out, "latest version ("+version+")") {
		t.Fatalf("current status failed: %d %s", code, out)
	}

	// 2. Build ahead of latest release
	sOld := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.1.0","html_url":"https://github.com/o/r"}`))
	}))
	defer sOld.Close()

	code, out, _ = runCLI(t, "", "update", "check", "-url", sOld.URL)
	if code != 0 || !strings.Contains(out, "newer than the latest release (0.1.0)") {
		t.Fatalf("ahead status failed: %d %s", code, out)
	}

	// 3. Hostile HTML URL dropped silently in human and JSON output
	sHostile := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"javascript:alert(1)"}`))
	}))
	defer sHostile.Close()

	code, out, _ = runCLI(t, "", "update", "check", "-url", sHostile.URL)
	if code != 0 || strings.Contains(out, "Release notes and files:") || strings.Contains(out, "javascript:") {
		t.Fatalf("hostile URL leaked to output: %d %s", code, out)
	}
	code, jsonOut, _ := runCLI(t, "", "update", "check", "-json", "-url", sHostile.URL)
	if code != 0 {
		t.Fatalf("json status failed: %d %s", code, jsonOut)
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil || parsed["url"] != "" || parsed["status"] != "newer" {
		t.Fatalf("unexpected json output: %q (%v)", jsonOut, err)
	}

	// 4. Plain non-loopback HTTP URL rejected cleanly with exit 1
	if code, _, errOut := runCLI(t, "", "update", "check", "-url", "http://example.com/latest"); code != 1 || !strings.Contains(errOut, "https") {
		t.Fatalf("plain http should fail with exit 1: %d %s", code, errOut)
	}

	// 5. Prerelease/draft/malformed JSON/HTTP 503 exit 1 with no stdout leakage, even with unwritable OFFGRID_DB.
	t.Setenv("OFFGRID_DB", filepath.Join(t.TempDir(), "missing", "dir", "never.db"))
	for name, body := range map[string]string{
		"draft":      `{"tag_name":"v9.0.0","draft":true}`,
		"prerelease": `{"tag_name":"v9.0.0","prerelease":true}`,
		"invalid":    `not-json`,
	} {
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		code, out, errOut := runCLI(t, "", "update", "check", "-json", "-url", badSrv.URL)
		badSrv.Close()
		if code != 1 || out != "" || errOut == "" {
			t.Errorf("%s: code=%d out=%q err=%q, want code=1 empty stdout non-empty stderr", name, code, out, errOut)
		}
	}

	// 6. Slow server hits CLI -timeout quickly with exit 1.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.Write([]byte(`{"tag_name":"v9.0.0"}`))
	}))
	defer slowSrv.Close()
	start := time.Now()
	if code, out, errOut := runCLI(t, "", "update", "check", "-url", slowSrv.URL, "-timeout", "30ms"); code != 1 || out != "" || errOut == "" || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("timeout test failed: code=%d out=%q err=%q elapsed=%v", code, out, errOut, time.Since(start))
	}

	// 7. JSON output on current and ahead builds contains exact expected schema.
	for _, tc := range []struct {
		srv    *httptest.Server
		status string
	}{
		{sCur, "current"},
		{sOld, "ahead"},
	} {
		code, out, _ := runCLI(t, "", "update", "check", "-json", "-url", tc.srv.URL)
		if code != 0 {
			t.Fatalf("%s json exited %d: %s", tc.status, code, out)
		}
		var doc map[string]string
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc["status"] != tc.status || doc["current"] != version || doc["url"] != "https://github.com/o/r" {
			t.Fatalf("%s bad json doc %q (%v)", tc.status, out, err)
		}
		if strings.Count(out, "\n") != 1 {
			t.Fatalf("%s json should be single-line: %q", tc.status, out)
		}
	}
}

func TestUpdateCLIConcurrencyAndURLValidation(t *testing.T) {
	// Invalid duration and non-loopback/userinfo URLs rejected cleanly.
	if code, _, _ := runCLI(t, "", "update", "check", "-timeout", "not-a-duration"); code != 2 {
		t.Fatalf("bad -timeout duration exited %d, want 2", code)
	}
	for _, badURL := range []string{
		"http://10.0.0.1/latest",
		"https://user:pass@github.com/o/r",
		"file:///etc/hosts",
	} {
		if code, out, _ := runCLI(t, "", "update", "check", "-url", badURL); code != 1 || out != "" {
			t.Errorf("%s: code=%d out=%q, want code=1 empty stdout", badURL, code, out)
		}
	}

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"https://github.com/o/r"}`))
	}))
	defer s.Close()

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out, errOut := runCLI(t, "", "update", "check", "-json", "-url", s.URL)
			if code != 0 || !strings.Contains(out, `"latest":"99.0.0"`) {
				t.Errorf("concurrent CLI failed: code=%d out=%q err=%q", code, out, errOut)
			}
		}()
	}
	wg.Wait()
}
