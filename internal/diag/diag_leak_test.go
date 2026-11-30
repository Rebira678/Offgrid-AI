package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"offgrid/internal/doctor"
)

func TestDiagExhaustivePIIAndSecretLeakMatrix(t *testing.T) {
	ctx := context.Background()

	secrets := []string{
		"AKIAIOSFODNN7EXAMPLE",
		"Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"super_secret_password_123",
		"-----BEGIN EC PRIVATE KEY-----",
		"admin_secret_token_xyz987",
		"user@internal.company.corp",
		"+1-555-867-5309",
	}

	dataDir := "/home/sensitiveuser/projects/offgrid/custom-site-data"
	homeDir := "/home/sensitiveuser"

	var doctorFindings []doctor.Check
	for i := range secrets {
		doctorFindings = append(doctorFindings, doctor.Check{
			Name:   "Check item",
			Status: "error",
			Detail: "Found issue at " + dataDir + "/leak" + string(rune('0'+i)),
			Fix:    "Inspect path " + homeDir + "/config.toml",
		})
	}

	envVars := []string{
		"AWS_SECRET_ACCESS_KEY=super_secret_password_123",
		"OFFGRID_TOKEN=admin_secret_token_xyz987",
		"PRIVATE_KEY=-----BEGIN EC PRIVATE KEY-----",
		"OFFGRID_NODE=node-alpha",
	}

	inputs := Inputs{
		Version:  "1.0.0",
		DBPath:   dataDir + "/site.db",
		StoreErr: errors.New("cannot read store in " + dataDir),
		Doctor:   doctorFindings,
		Env:      envVars,
		Now:      time.Now(),
	}

	// We override scrub logic verification by simulating dataDir & homeDir
	zipBytes, err := Build(ctx, inputs)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid zip output: %v", err)
	}

	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(rc)
		rc.Close()
		content := buf.String()

		// 1. Data directory must never appear raw
		if strings.Contains(content, dataDir) {
			t.Errorf("file %s leaked raw dataDir %s", f.Name, dataDir)
		}

		// 2. Secret values from env must not appear
		if strings.Contains(content, "super_secret_password_123") {
			t.Errorf("file %s leaked env secret value", f.Name)
		}
		if strings.Contains(content, "admin_secret_token_xyz987") {
			t.Errorf("file %s leaked OFFGRID_ env secret value", f.Name)
		}
		if strings.Contains(content, "-----BEGIN EC PRIVATE KEY-----") {
			t.Errorf("file %s leaked private key value", f.Name)
		}

		// 3. Only OFFGRID_ variable names should appear, never non-OFFGRID_ names
		if strings.Contains(content, "AWS_SECRET_ACCESS_KEY") {
			t.Errorf("file %s leaked non-OFFGRID env variable name", f.Name)
		}
		if strings.Contains(content, "PRIVATE_KEY") {
			t.Errorf("file %s leaked non-OFFGRID env variable name", f.Name)
		}
	}
}
