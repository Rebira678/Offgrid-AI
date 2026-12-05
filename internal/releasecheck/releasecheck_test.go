package releasecheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const root = "../.."

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEveryActionIsPinnedToACommit(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if len(files) < 5 {
		t.Fatalf("found %d workflows", len(files))
	}
	use := regexp.MustCompile(`(?m)^\s*(?:-\s*)?uses:\s*(\S+)(.*)$`)
	pinned := regexp.MustCompile(`^[\w./-]+@[0-9a-f]{40}$`)
	n := 0
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, m := range use.FindAllStringSubmatch(string(b), -1) {
			n++
			if strings.HasPrefix(m[1], "./") {
				continue
			}
			if !pinned.MatchString(m[1]) {
				t.Errorf("%s: %s is not pinned to a 40-character commit (a tag can be moved)", filepath.Base(f), m[1])
			}
			if !regexp.MustCompile(`#\s*v\d`).MatchString(m[2]) {
				t.Errorf("%s: %s has no `# vX.Y.Z` comment saying which release the commit is", filepath.Base(f), m[1])
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d `uses:` lines found; the check is not looking", n)
	}
}

func TestGoReleaserFile(t *testing.T) {
	g := read(t, ".goreleaser.yaml")
	for _, want := range []string{"version: 2", "CGO_ENABLED=1", "-trimpath", "-X main.version={{ .Version }}", "goarch: [amd64, arm64]", "goos: [linux]",
		"aarch64-linux-gnu-gcc", "algorithm: sha256", "name_template: SHA256SUMS", "artifacts: checksum", "sign-blob", "--bundle=${signature}",
		"libc6 (>= 2.35)", "spdx-json", "mod_timestamp", "go mod verify", "formats: [deb]", "formats: [tar.gz]"} {
		if !strings.Contains(g, want) {
			t.Errorf(".goreleaser.yaml lacks %q", want)
		}
	}
	// Every file the archive and the package name must exist.
	for _, m := range regexp.MustCompile(`(?m)^\s+(?:-\s+)?(?:src:\s*)?((?:LICENSE|README\.md|docs/[\w./-]+))\s*$`).FindAllStringSubmatch(g, -1) {
		if _, err := os.Stat(filepath.Join(root, m[1])); err != nil {
			t.Errorf("the release names %s, which is not in the repo", m[1])
		}
	}
	// A service or a user must not sneak into the package: it starts nothing on its own.
	for _, bad := range []string{"systemd", "scripts:", "postinstall", "preinstall", "/etc/"} {
		if strings.Contains(g, bad) {
			t.Errorf("the package definition mentions %q; it must install files only", bad)
		}
	}
	// The binary's version var is the one the build stamps.
	if !strings.Contains(read(t, "cmd/offgrid/main.go"), "var version = ") {
		t.Error("main.version is not a var; the stamp would do nothing")
	}
}

func TestReleaseWorkflowPermissions(t *testing.T) {
	w := read(t, ".github/workflows/release.yml")
	if !regexp.MustCompile(`(?m)^permissions:\n\s+contents: read\n`).MatchString(w) {
		t.Error("the workflow's default permission must be read-only")
	}
	if strings.Contains(w, "pull_request") {
		t.Error("a release must not be triggerable from a pull request")
	}
	if !strings.Contains(w, `tags: ["v*"]`) {
		t.Error("the release must run only on a version tag")
	}
	if strings.Count(w, "id-token: write") != 1 || strings.Count(w, "contents: write") != 1 {
		t.Error("write permissions must appear exactly once each, on the release job only")
	}
	jobs := regexp.MustCompile(`(?m)^  (\w+):\n`).FindAllStringSubmatch(w[strings.Index(w, "\njobs:"):], -1)
	var names []string
	for _, j := range jobs {
		names = append(names, j[1])
	}
	if strings.Join(names, ",") != "test,release,reproduce" {
		t.Errorf("jobs: %v", names)
	}
	rel := w[strings.Index(w, "\n  release:"):strings.Index(w, "\n  reproduce:")]
	if !strings.Contains(rel, "id-token: write") || !strings.Contains(rel, "attestations: write") {
		t.Error("signing and provenance permissions belong on the release job")
	}
	if !regexp.MustCompile(`version: v2\.\d+\.\d+`).MatchString(w) || strings.Contains(w, "version: latest") || strings.Contains(w, "~>") {
		t.Error("GoReleaser must be pinned to an exact version")
	}
	if !regexp.MustCompile(`cosign-release: v2\.\d+\.\d+`).MatchString(w) {
		t.Error("cosign must be pinned to an exact version")
	}
	for _, s := range regexp.MustCompile(`scripts/[\w.-]+\.sh`).FindAllString(w, -1) {
		fi, err := os.Stat(filepath.Join(root, s))
		if err != nil || fi.Mode()&0o111 == 0 {
			t.Errorf("%s is missing or not executable", s)
		}
	}
	// Untrusted text must not reach a shell: no ${{ github.event... }} inside run steps.
	if strings.Contains(w, "github.event") || strings.Contains(w, "github.head_ref") {
		t.Error("an event field is used in the release workflow")
	}
}

func TestScriptsParse(t *testing.T) {
	for _, s := range []string{"repro-check.sh", "verify-release.sh", "deb-smoke.sh", "beta-gate.sh"} {
		if out, err := exec.Command("bash", "-n", filepath.Join(root, "scripts", s)).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", s, err, out)
		}
	}
}

func TestVerifyReleaseRefusesATamperedFileAndAMissingSignature(t *testing.T) {
	d := t.TempDir()
	write := func(n, c string) {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.tar.gz", "hello")
	sum, _ := exec.Command("sha256sum", filepath.Join(d, "a.tar.gz")).Output()
	write("SHA256SUMS", strings.Replace(string(sum), d+"/", "", 1))
	write("SHA256SUMS.sigstore.json", "{}")
	write("a.tar.gz", "tampered")
	out, err := exec.Command("bash", filepath.Join(root, "scripts", "verify-release.sh"), d).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "FAILED") {
		t.Fatalf("a tampered file passed:\n%s", out)
	}
	os.Remove(filepath.Join(d, "SHA256SUMS.sigstore.json"))
	if out, err := exec.Command("bash", filepath.Join(root, "scripts", "verify-release.sh"), d).CombinedOutput(); err == nil || !strings.Contains(string(out), "need SHA256SUMS") {
		t.Fatalf("a missing signature passed:\n%s", out)
	}
}

func TestBuildIsReproducible(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program twice (about 20 s); CI runs scripts/repro-check.sh itself")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "repro-check.sh"), "--version", "0.0.0-test")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "reproducible: byte-identical") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Day 58: releases must be built with a supported Go (1.22 is end of life), and the reproducibility check must use
// the same toolchain as the release it checks.
func TestReleaseToolchainIsSupportedAndSharedWithTheReproCheck(t *testing.T) {
	re := regexp.MustCompile(`go-version: "(1\.\d+\.\d+)"`)
	rel := re.FindAllStringSubmatch(read(t, ".github/workflows/release.yml"), -1)
	if len(rel) != 3 {
		t.Fatalf("release.yml pins %d Go versions, want one per job (3)", len(rel))
	}
	ci := read(t, ".github/workflows/ci.yml")
	repro := re.FindStringSubmatch(ci[strings.Index(ci, "\n  repro:"):])
	if repro == nil {
		t.Fatal("the repro job does not pin a Go version")
	}
	for _, m := range append(rel, repro) {
		minor, _ := strconv.Atoi(strings.Split(m[1], ".")[1])
		if minor < 24 {
			t.Errorf("Go %s is not a supported release toolchain", m[1])
		}
		if m[1] != rel[0][1] {
			t.Errorf("toolchains differ: %s and %s", m[1], rel[0][1])
		}
	}
}
