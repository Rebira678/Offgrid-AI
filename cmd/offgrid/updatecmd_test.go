package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateCheckNotifiesAndNeverWrites(t *testing.T) {
	t.Setenv("OFFGRID_DB", "")
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	hits := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"https://github.com/o/r/releases/tag/v99.0.0"}`))
	}))
	defer s.Close()
	code, out, _ := runCLI(t, "", "update", "check", "-url", s.URL)
	if code != 0 || !strings.Contains(out, "newer version is available: 99.0.0") || !strings.Contains(out, "Nothing was downloaded") || !strings.Contains(out, "releases/tag/v99.0.0") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, out, _ = runCLI(t, "", "update", "check", "-json", "-url", s.URL)
	if code != 0 || !strings.Contains(out, `"status":"newer"`) {
		t.Fatalf("%d %s", code, out)
	}
	if hits != 2 {
		t.Fatalf("%d requests", hits)
	}
	// It leaves nothing behind.
	if ents, _ := readDirNames(dir); len(ents) != 0 {
		t.Fatalf("update check wrote files: %v", ents)
	}
	// Offline: exit 1 with a plain message, not a stack of text.
	s.Close()
	if code, _, e := runCLI(t, "", "update", "check", "-url", s.URL, "-timeout", "1s"); code != 1 || !strings.Contains(e, "could not reach") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := runCLI(t, "", "update", "install"); code != 2 {
		t.Fatal("no install command exists")
	}
}

// Nothing else in the program may ask the network for a version on its own.
func TestNoOtherCodePathCallsTheUpdateCheck(t *testing.T) {
	out, err := grepGo("update.Check(")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || !strings.HasSuffix(out[0], "updatecmd.go") {
		t.Fatalf("update.Check is called from: %v", out)
	}
}

func readDirNames(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out, err
}

// grepGo lists the non-test Go files in the module that contain s.
func grepGo(s string) ([]string, error) {
	var out []string
	err := filepath.WalkDir("../..", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "internal/update/") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(b), s) {
			out = append(out, p)
		}
		return err
	})
	return out, err
}
