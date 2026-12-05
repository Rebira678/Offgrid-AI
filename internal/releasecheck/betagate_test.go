package releasecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A repository that should pass the beta gate, built in a temp dir.
func gateRepo(t *testing.T) (dir, verdict string) {
	t.Helper()
	dir = t.TempDir()
	w := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("go.mod", "module x\n\ngo 1.22\n\nrequire (\n\tgithub.com/mattn/go-sqlite3 v1.14.49\n)\n")
	w("docs/pilot/soak-report.md", "Soak report\n\nCount: 0. (Must be zero.)\n")
	w("CHANGELOG.md", "# Changelog\n\n## [1.0.0-beta.1] - 2026-12-04\n\nFirst beta.\n")
	w("docs/public-beta-writeup.md", "Write-up\n")
	w("docs/next-30-days.md", "Plan\n")
	w("docs/known-issues.md", "Known\n")
	verdict = filepath.Join(dir, "verdict.txt")
	w("verdict.txt", "PASS  state hash identical\nPASS  no lost writes\n\nSOAK PASSED (every check above)\n")
	return dir, verdict
}

func runGate(t *testing.T, dir, tag, verdict string) (string, bool) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "beta-gate.sh"), tag, verdict)
	cmd.Env = append(os.Environ(), "ROOT="+dir)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func TestBetaGatePassesACompleteRepository(t *testing.T) {
	dir, v := gateRepo(t)
	out, ok := runGate(t, dir, "v1.0.0-beta.1", v)
	if !ok || !strings.Contains(out, "GO:") {
		t.Fatalf("a complete repository was refused:\n%s", out)
	}
}

func TestBetaGateRefusesEachMissingPromise(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(dir, verdict string)
		tag    string
		want   string
	}{
		{"bad tag", func(string, string) {}, "v1.0.0", "not of the form"},
		{"rc tag rejected", func(string, string) {}, "v1.0.0-rc.1", "not of the form"},
		{"tag missing v prefix", func(string, string) {}, "1.0.0-beta.1", "not of the form"},
		{"tag missing beta number", func(string, string) {}, "v1.0.0-beta", "not of the form"},
		{"missing go.mod", func(d, _ string) { os.Remove(filepath.Join(d, "go.mod")) }, "v1.0.0-beta.1", "go-sqlite3 is vmissing"},
		{"old sqlite", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "go.mod"), []byte("module x\n\nrequire github.com/mattn/go-sqlite3 v1.14.22\n"), 0o644)
		}, "v1.0.0-beta.1", "go-sqlite3 is v1.14.22"},
		{"sqlite 1.14.5 sorts below 1.14.49", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "go.mod"), []byte("module x\n\nrequire github.com/mattn/go-sqlite3 v1.14.5\n"), 0o644)
		}, "v1.0.0-beta.1", "go-sqlite3 is v1.14.5"},
		{"failed soak", func(_, v string) {
			os.WriteFile(v, []byte("FAIL  no lost writes\n\nSOAK FAILED\n"), 0o644)
		}, "v1.0.0-beta.1", "soak verdict"},
		{"passed line but a failing check", func(_, v string) {
			os.WriteFile(v, []byte("FAIL  memory\n\nSOAK PASSED (every check above)\n"), 0o644)
		}, "v1.0.0-beta.1", "soak verdict"},
		{"no verdict file", func(_, v string) { os.Remove(v) }, "v1.0.0-beta.1", "soak verdict"},
		{"verdict is a directory", func(_, v string) {
			os.Remove(v)
			os.MkdirAll(v, 0o755)
		}, "v1.0.0-beta.1", "soak verdict"},
		{"missing soak report", func(d, _ string) {
			os.Remove(filepath.Join(d, "docs/pilot/soak-report.md"))
		}, "v1.0.0-beta.1", "blanks"},
		{"blank soak report", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/pilot/soak-report.md"), []byte("Count: ___.\n"), 0o644)
		}, "v1.0.0-beta.1", "blanks"},
		{"open data-loss bugs", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/pilot/soak-report.md"), []byte("Count: 2.\n"), 0o644)
		}, "v1.0.0-beta.1", "Count: 0"},
		{"count 10 is not zero", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/pilot/soak-report.md"), []byte("Count: 10.\n"), 0o644)
		}, "v1.0.0-beta.1", "Count: 0"},
		{"count 00 is not single zero", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/pilot/soak-report.md"), []byte("Count: 00.\n"), 0o644)
		}, "v1.0.0-beta.1", "Count: 0"},
		{"count 07 is not zero", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/pilot/soak-report.md"), []byte("Count: 07.\n"), 0o644)
		}, "v1.0.0-beta.1", "Count: 0"},
		{"missing changelog", func(d, _ string) {
			os.Remove(filepath.Join(d, "CHANGELOG.md"))
		}, "v1.0.0-beta.1", "no '## [1.0.0-beta.1]'"},
		{"no changelog entry", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "CHANGELOG.md"), []byte("# Changelog\n"), 0o644)
		}, "v1.0.0-beta.1", "no '## [1.0.0-beta.1]'"},
		{"changelog beta.10 does not satisfy beta.1", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "CHANGELOG.md"), []byte("# Changelog\n\n## [1.0.0-beta.10] - 2026-12-04\n"), 0o644)
		}, "v1.0.0-beta.1", "no '## [1.0.0-beta.1]'"},
		{"placeholder left", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/public-beta-writeup.md"), []byte("Soak: {{SOAK_RESULT}}\n"), 0o644)
		}, "v1.0.0-beta.1", "placeholders left"},
		{"changelog placeholder left", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "CHANGELOG.md"), []byte("## [1.0.0-beta.1] - {{RELEASE_DATE}}\n"), 0o644)
		}, "v1.0.0-beta.1", "placeholders left"},
		{"known-issues placeholder left", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/known-issues.md"), []byte("- {{OPEN_ISSUE}}\n"), 0o644)
		}, "v1.0.0-beta.1", "placeholders left"},
		{"numeric placeholder WEEK_1 left", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "docs/next-30-days.md"), []byte("| 1 | {{WEEK_1}} | done |\n"), 0o644)
		}, "v1.0.0-beta.1", "placeholders left"},
		{"feedback placeholder left", func(d, _ string) {
			os.MkdirAll(filepath.Join(d, "docs/pilot"), 0o755)
			os.WriteFile(filepath.Join(d, "docs/pilot/feedback.md"), []byte("Send to: {{FEEDBACK_ADDRESS}}\n"), 0o644)
		}, "v1.0.0-beta.1", "placeholders left"},
		{"changelog regex dot trick rejected", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "CHANGELOG.md"), []byte("# Changelog\n\n## [1X0Y0-betaZ1]\n"), 0o644)
		}, "v1.0.0-beta.1", "no '## [1.0.0-beta.1]'"},
		{"soak passed without any PASS check line", func(_, v string) {
			os.WriteFile(v, []byte("SOAK PASSED (fake)\n"), 0o644)
		}, "v1.0.0-beta.1", "soak verdict"},
		{"sqlite 1.14.48 is one patch too old", func(d, _ string) {
			os.WriteFile(filepath.Join(d, "go.mod"), []byte("module x\n\nrequire github.com/mattn/go-sqlite3 v1.14.48\n"), 0o644)
		}, "v1.0.0-beta.1", "go-sqlite3 is v1.14.48"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, v := gateRepo(t)
			c.mutate(dir, v)
			out, ok := runGate(t, dir, c.tag, v)
			if ok {
				t.Fatalf("the gate passed:\n%s", out)
			}
			if !strings.Contains(out, c.want) || !strings.Contains(out, "NO-GO") {
				t.Fatalf("want a refusal mentioning %q, got:\n%s", c.want, out)
			}
		})
	}
}

// The real repository must NOT pass today: the soak and the SQLite bump are the user's to do. If this ever
// passes with no verdict file, the gate has stopped checking.
func TestBetaGateRefusesTheRepositoryWithoutASoakVerdict(t *testing.T) {
	out, ok := runGate(t, root, "v1.0.0-beta.1", filepath.Join(t.TempDir(), "none.txt"))
	if ok {
		t.Fatalf("the gate passed with no soak verdict:\n%s", out)
	}
}

