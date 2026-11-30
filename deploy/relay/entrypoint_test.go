package relay_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelayEntrypointScriptExecution(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found in PATH")
	}

	// Build a temporary offgrid binary
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "bin", "offgrid")
	if err := os.MkdirAll(filepath.Dir(binPath), 0755); err != nil {
		t.Fatal(err)
	}

	buildCmd := exec.Command("go", "build", "-o", binPath, "offgrid/cmd/offgrid")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v: %s", err, string(out))
	}

	// Path to entrypoint.sh
	entrypointPath, err := filepath.Abs("entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}

	dataDir := filepath.Join(tmpDir, "nested", "data")
	keyPath := filepath.Join(dataDir, "device.key")

	cmd := exec.Command("sh", entrypointPath, "echo", "RELAY_PAYLOAD_SUCCESS")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "PATH=") && !strings.HasPrefix(e, "OFFGRID_IDENTITY_KEY=") {
			env = append(env, e)
		}
	}
	env = append(env,
		"PATH="+filepath.Dir(binPath)+":"+os.Getenv("PATH"),
		"OFFGRID_IDENTITY_KEY="+keyPath,
	)
	cmd.Env = env

	outBytes, err := cmd.CombinedOutput()
	output := string(outBytes)
	if err != nil {
		t.Fatalf("entrypoint.sh execution failed: %v\nOutput: %s", err, output)
	}

	// 1. Verify key directory was created and key file exists
	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("expected key file to exist at %s: %v", keyPath, err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Errorf("expected key permissions 0600, got %o", fi.Mode().Perm())
	}

	// 2. Verify stdout output contains device key notice and our payload command
	if !strings.Contains(output, "offgrid relay: device key") {
		t.Errorf("missing device key log line in: %s", output)
	}
	if !strings.Contains(output, "RELAY_PAYLOAD_SUCCESS") {
		t.Errorf("missing command output in: %s", output)
	}
}
