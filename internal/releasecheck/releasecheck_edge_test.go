package releasecheck

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	if err == nil || !strings.Contains(string(out), "no properly formatted checksum lines found") {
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
	for _, want := range []string{"-timeout=20m", "repro:", "ubuntu-22.04", "go-version-file: go.mod", "scripts/repro-check.sh"} {
		if !strings.Contains(ci, want) {
			t.Errorf("ci.yml missing %q", want)
		}
	}

	eval := read(t, ".github/workflows/eval.yml")
	if !strings.Contains(eval, "git add -f docs/eval/history.csv") {
		t.Error("eval.yml must pass -f to git add docs/eval/history.csv because *.csv is gitignored")
	}

	gov := read(t, ".github/workflows/govulncheck.yml")
	if strings.Contains(gov, "govulncheck@latest") {
		t.Error("govulncheck.yml must pin govulncheck to an explicit version tag")
	}
}

