package releasecheck

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReproCheckArgumentErrorsAndTamperedArchive(t *testing.T) {
	script := filepath.Join(root, "scripts", "repro-check.sh")

	for _, args := range [][]string{
		{"--version"},
		{"--against"},
		{"--unknown"},
	} {
		out, err := exec.Command("bash", append([]string{script}, args...)...).CombinedOutput()
		if err == nil {
			t.Errorf("repro-check.sh %v unexpectedly passed:\n%s", args, out)
		}
	}

	if testing.Short() {
		return
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}

	// Build a tampered tar.gz archive and verify --against rejects it.
	badArchive := filepath.Join(t.TempDir(), "offgrid-v0.0.0-test-linux-amd64.tar.gz")
	f, err := os.Create(badArchive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	payload := []byte("tampered-binary-bytes")
	if err := tw.WriteHeader(&tar.Header{Name: "offgrid-v0.0.0-test-linux-amd64/offgrid", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	f.Close()

	out, err := exec.Command("bash", script, "--version", "0.0.0-test", "--against", badArchive).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "NOT reproducible") {
		t.Fatalf("tampered archive should fail reproducibility check:\nerr=%v\n%s", err, out)
	}
}

func TestVerifyReleaseEmptyListingAndMissingArgs(t *testing.T) {
	script := filepath.Join(root, "scripts", "verify-release.sh")
	if _, err := exec.Command("bash", script).CombinedOutput(); err == nil {
		t.Fatal("verify-release.sh without DIR unexpectedly succeeded")
	}

	// Empty SHA256SUMS fails checksum parsing cleanly.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(""), 0o600)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS.sigstore.json"), []byte("{}"), 0o600)
	out, err := exec.Command("bash", script, dir).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "no properly formatted") {
		t.Fatalf("empty SHA256SUMS should fail cleanly:\nerr=%v\n%s", err, out)
	}

	// Valid SHA256SUMS listing files not present locally must fail cleanly.
	validLine := strings.Repeat("0", 64) + "  missing-release-file.tar.gz\n"
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(validLine), 0o600)
	out, err = exec.Command("bash", script, dir).CombinedOutput()
	if err == nil || (!strings.Contains(string(out), "no file was verified") && !strings.Contains(string(out), "none of the files")) {
		t.Fatalf("unmatched SHA256SUMS should fail:\nerr=%v\n%s", err, out)
	}
}

func TestDebSmokeArgumentValidation(t *testing.T) {
	script := filepath.Join(root, "scripts", "deb-smoke.sh")
	if _, err := exec.Command("bash", script).CombinedOutput(); err == nil {
		t.Fatal("deb-smoke.sh with missing args unexpectedly succeeded")
	}
	if os.Geteuid() != 0 {
		out, err := exec.Command("bash", script, "dummy.deb", "1.0.0").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "run as root") {
			t.Fatalf("non-root deb-smoke should refuse cleanly:\nerr=%v\n%s", err, out)
		}
	}
}

func TestWorkflowInvariantsAndEvalHistoryForceAdd(t *testing.T) {
	ci := read(t, ".github/workflows/ci.yml")
	for _, want := range []string{"-timeout=20m", "repro:", "ubuntu-22.04", `go-version: "1.24.7"`, "scripts/repro-check.sh"} {
		if !strings.Contains(ci, want) {
			t.Errorf("ci.yml missing %q", want)
		}
	}

	eval := read(t, ".github/workflows/eval.yml")
	if !strings.Contains(eval, "git add -f docs/eval/history.csv") {
		t.Error("eval.yml must pass -f to git add docs/eval/history.csv because *.csv is gitignored")
	}

	gov := read(t, ".github/workflows/govulncheck.yml")
	if strings.Contains(gov, "govulncheck@latest") || strings.Contains(gov, "govulncheck@v1.1.4") {
		t.Error("govulncheck.yml must pin a Go 1.27-compatible govulncheck version tag (not @latest or stale @v1.1.4)")
	}
}

func TestVerifyReleaseMocksRegexEscapeSpacesAndMissingCosign(t *testing.T) {
	script, err := filepath.Abs(filepath.Join(root, "scripts", "verify-release.sh"))
	if err != nil {
		t.Fatal(err)
	}

	// Non-existent dir and excessive args rejected cleanly.
	if out, err := exec.Command("bash", script, filepath.Join(t.TempDir(), "does-not-exist")).CombinedOutput(); err == nil || !strings.Contains(string(out), "not a directory") {
		t.Fatalf("missing dir should fail cleanly:\nerr=%v\n%s", err, out)
	}
	if out, err := exec.Command("bash", script, t.TempDir(), "v1.0.0", "extra").CombinedOutput(); err == nil || !strings.Contains(string(out), "usage:") {
		t.Fatalf("too many args should fail cleanly:\nerr=%v\n%s", err, out)
	}

	// Prepare valid checksum + dummy bundle with a filename containing a space.
	relDir := t.TempDir()
	artName := "offgrid release.tar.gz"
	if err := os.WriteFile(filepath.Join(relDir, artName), []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	sumCmd := exec.Command("sha256sum", artName)
	sumCmd.Dir = relDir
	sumOut, err := sumCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "SHA256SUMS"), sumOut, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "SHA256SUMS.sigstore.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Isolated PATH containing only sha256sum + sed (no cosign) -> actionable error.
	binNoCosign := isolatedToolDir(t, "sha256sum", "sed")
	cmd := exec.Command("/bin/bash", script, relDir, "v1.0.0")
	cmd.Env = []string{"PATH=" + binNoCosign, "LC_ALL=C"}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "cosign is required") {
		t.Fatalf("missing cosign error unexpected:\nerr=%v\n%s", err, out)
	}

	// Fake cosign + fake gh to verify regex escaping and filename space preservation.
	binDir := t.TempDir()
	cosignLog := filepath.Join(t.TempDir(), "cosign.log")
	ghLog := filepath.Join(t.TempDir(), "gh.log")
	cosignStub := "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > \"" + cosignLog + "\"\n"
	ghStub := "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > \"" + ghLog + "\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "cosign"), []byte(cosignStub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(ghStub), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd = exec.Command("bash", script, relDir, "v1.0.0-rc.1+build.2")
	cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"), "OFFGRID_REPO=my.org/off.grid")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "verified") {
		t.Fatalf("verify-release with stubs failed: %v\n%s", err, out)
	}

	gotCosign, err := os.ReadFile(cosignLog)
	if err != nil {
		t.Fatal(err)
	}
	wantRE := `^https://github.com/my\.org/off\.grid/\.github/workflows/release\.yml@refs/tags/v1\.0\.0-rc\.1\+build\.2$`
	if !strings.Contains(string(gotCosign), wantRE) {
		t.Fatalf("cosign regex did not escape metacharacters:\ngot:\n%s\nwant line: %s", gotCosign, wantRE)
	}

	gotGH, err := os.ReadFile(ghLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotGH), artName) {
		t.Fatalf("gh attestation did not receive intact filename with space:\n%s", gotGH)
	}
}

func TestReproCheckFailFastValidationAndRelativeAgainst(t *testing.T) {
	script, err := filepath.Abs(filepath.Join(root, "scripts", "repro-check.sh"))
	if err != nil {
		t.Fatal(err)
	}

	// Fail fast checks must complete almost instantly before running two full builds.
	start := time.Now()
	for _, args := range [][]string{
		{"--version", ""},
		{"--version", "1.0.0 -x"},
		{"--against", "/nonexistent/archive.tar.gz"},
	} {
		out, err := exec.Command("bash", append([]string{script}, args...)...).CombinedOutput()
		if err == nil {
			t.Errorf("repro-check.sh %v unexpectedly succeeded:\n%s", args, out)
		}
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("fail-fast validation took too long (%v); likely compiled unnecessarily", time.Since(start))
	}

	if testing.Short() {
		return
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}

	// Relative --against from a completely different working directory must resolve properly.
	workDir := t.TempDir()
	emptyArchive := filepath.Join(workDir, "empty.tar.gz")
	f, err := os.Create(emptyArchive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	payload := []byte("readme")
	if err := tw.WriteHeader(&tar.Header{Name: "offgrid-v1.0.0-linux-amd64/README.md", Mode: 0o644, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	f.Close()

	cmd := exec.Command("bash", script, "--version", "0.0.0-test", "--against", "empty.tar.gz")
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "unique offgrid binary") {
		t.Fatalf("relative --against without offgrid binary unexpected result:\nerr=%v\n%s", err, out)
	}
}

func TestDebSmokeInvalidInputsAndDocsiteConfig(t *testing.T) {
	script := filepath.Join(root, "scripts", "deb-smoke.sh")
	for _, args := range [][]string{
		{},
		{"only-one"},
		{"a.deb", "1.0.0", "extra"},
		{"missing.deb", "1.0.0"},
	} {
		if _, err := exec.Command("bash", append([]string{script}, args...)...).CombinedOutput(); err == nil {
			t.Errorf("deb-smoke.sh %v unexpectedly succeeded", args)
		}
	}

	siteCfg := read(t, "docs/site/site.json")
	for _, want := range []string{
		`"slug": "releasing"`, `"src": "docs/releasing.md"`,
		`"slug": "pilot-guide"`, `"src": "docs/pilot/guide.md"`,
		`"slug": "report-a-bug"`, `"src": "docs/pilot/report-a-bug.md"`,
		`"slug": "data-collected"`, `"src": "docs/pilot/data-collected.md"`,
		`"slug": "upgrading"`, `"src": "docs/upgrading.md"`,
		`"slug": "known-issues"`, `"src": "docs/known-issues.md"`,
		`"slug": "freeze"`, `"src": "docs/freeze.md"`,
		`"slug": "beta-writeup"`, `"src": "docs/public-beta-writeup.md"`,
		`"slug": "next-30-days"`, `"src": "docs/next-30-days.md"`,
	} {
		if !strings.Contains(siteCfg, want) {
			t.Errorf("docs/site/site.json missing %s", want)
		}
	}
}

func TestReleasePipelineContractAndRealStampedBinaryEndToEnd(t *testing.T) {
	// 1. GoReleaser and release.yml must agree on maintainer, tarball naming, and checksums.
	gr := read(t, ".goreleaser.yaml")
	if strings.Contains(gr, "invalid.example") {
		t.Fatal(".goreleaser.yaml still contains placeholder email invalid.example")
	}
	for _, want := range []string{
		`name_template: "offgrid-v{{ .Version }}-linux-{{ .Arch }}"`,
		`wrap_in_directory: true`,
		`file_name_template: "offgrid_{{ .Version }}_{{ .Arch }}"`,
		`prerelease: auto`,
		`-buildvcs=false`,
	} {
		if !strings.Contains(gr, want) {
			t.Errorf(".goreleaser.yaml missing %s", want)
		}
	}
	rel := read(t, ".github/workflows/release.yml")
	for _, want := range []string{
		`offgrid-"${GITHUB_REF_NAME}"-linux-amd64.tar.gz`,
		`/tmp/offgrid-"${GITHUB_REF_NAME}"-linux-amd64/offgrid version`,
		`subject-checksums: dist/SHA256SUMS`,
		`scripts/repro-check.sh --against "/tmp/pub/offgrid-${tag}-linux-amd64.tar.gz" --version "${tag#v}"`,
	} {
		if !strings.Contains(rel, want) {
			t.Errorf(".github/workflows/release.yml missing %s", want)
		}
	}

	if testing.Short() {
		return
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}

	// 2. Build a real binary stamped with v1.0.0-beta.2 flags, run smoke commands on it,
	//    package it in the GoReleaser layout, and verify scripts/repro-check.sh --against succeeds!
	work := t.TempDir()
	bin := filepath.Join(work, "offgrid")
	const testVer = "1.0.0-beta.2"
	buildCmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -X main.version="+testVer, "-o", bin, "./cmd/offgrid")
	buildCmd.Dir = root
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=1")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("stamped build failed: %v\n%s", err, out)
	}

	if out, err := exec.Command(bin, "version").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "offgrid "+testVer {
		t.Fatalf("stamped offgrid version = %q (%v), want %q", out, err, "offgrid "+testVer)
	}
	dbPath := filepath.Join(work, "smoke.db")
	if out, err := exec.Command(bin, "exec", "-db", dbPath, `{"intent":"create_task","title":"pre-tag smoke","site":"1"}`).CombinedOutput(); err != nil || !strings.Contains(string(out), "Created T1") {
		t.Fatalf("stamped exec failed: %v\n%s", err, out)
	}
	bakDir := filepath.Join(work, "bak")
	if out, err := exec.Command(bin, "backup", "create", "-db", dbPath, "-out", bakDir).CombinedOutput(); err != nil {
		t.Fatalf("stamped backup create failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "backup", "verify", bakDir).CombinedOutput(); err != nil || !strings.Contains(string(out), "ok:") {
		t.Fatalf("stamped backup verify failed: %v\n%s", err, out)
	}

	// Pack into GoReleaser tarball structure and verify repro-check.sh --against passes byte-identically.
	archive := filepath.Join(work, "offgrid-v"+testVer+"-linux-amd64.tar.gz")
	binBytes, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "offgrid-v" + testVer + "-linux-amd64/offgrid", Mode: 0o755, Size: int64(len(binBytes))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binBytes); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	f.Close()

	reproScript, _ := filepath.Abs(filepath.Join(root, "scripts", "repro-check.sh"))
	if out, err := exec.Command("bash", reproScript, "--version", testVer, "--against", archive).CombinedOutput(); err != nil || !strings.Contains(string(out), "reproducible: byte-identical") {
		t.Fatalf("repro-check.sh --against real archive failed: %v\n%s", err, out)
	}
}

func TestVerifyReleasePartialDownloadAndFailureShortCircuits(t *testing.T) {
	script, _ := filepath.Abs(filepath.Join(root, "scripts", "verify-release.sh"))
	relDir := t.TempDir()
	os.WriteFile(filepath.Join(relDir, "fileA.tar.gz"), []byte("alpha"), 0o600)
	// fileB.tar.gz is listed in SHA256SUMS, but intentionally not downloaded (--ignore-missing).
	sumCmd := exec.Command("sha256sum", "fileA.tar.gz")
	sumCmd.Dir = relDir
	sumA, err := sumCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(relDir, "SHA256SUMS"), append(sumA, []byte(strings.Repeat("a", 64)+"  fileB.tar.gz\n")...), 0o600)
	os.WriteFile(filepath.Join(relDir, "SHA256SUMS.sigstore.json"), []byte("{}"), 0o600)

	// 1. Failing cosign must stop before running gh attestation verify.
	binFailCosign := t.TempDir()
	ghMarker := filepath.Join(t.TempDir(), "gh.ran")
	os.WriteFile(filepath.Join(binFailCosign, "cosign"), []byte("#!/usr/bin/env bash\nexit 1\n"), 0o755)
	os.WriteFile(filepath.Join(binFailCosign, "gh"), []byte("#!/usr/bin/env bash\ntouch \""+ghMarker+"\"\n"), 0o755)
	cmd := exec.Command("bash", script, relDir, "v1.0.0-beta.2")
	cmd.Env = append(os.Environ(), "PATH="+binFailCosign+":"+os.Getenv("PATH"))
	if _, err := cmd.CombinedOutput(); err == nil {
		t.Fatal("verify-release passed when cosign failed")
	}
	if _, err := os.Stat(ghMarker); err == nil {
		t.Fatal("gh ran even though cosign failed")
	}

	// 2. Passing cosign without gh skips step 3 cleanly and verifies only fileA.
	binNoGH := isolatedToolDir(t, "sha256sum", "sed")
	os.WriteFile(filepath.Join(binNoGH, "cosign"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	cmd = exec.Command("/bin/bash", script, relDir, "v1.0.0-beta.2")
	cmd.Env = []string{"PATH=" + binNoGH, "LC_ALL=C"}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "verified") || !strings.Contains(string(out), "skipped:") {
		t.Fatalf("partial download without gh failed: %v\n%s", err, out)
	}
}

func isolatedToolDir(t *testing.T, tools ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range tools {
		p, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("LookPath(%q): %v", name, err)
		}
		if err := os.Symlink(p, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
