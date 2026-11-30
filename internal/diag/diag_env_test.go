package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"testing"
)

func extractReport(b []byte) (Report, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return Report{}, err
	}
	for _, f := range zr.File {
		if f.Name == "report.json" {
			rc, err := f.Open()
			if err != nil {
				return Report{}, err
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				return Report{}, err
			}
			var rep Report
			if err := json.Unmarshal(data, &rep); err != nil {
				return Report{}, err
			}
			return rep, nil
		}
	}
	return Report{}, fmt.Errorf("report.json not found in zip")
}

func TestDiagEnvIsolationAndDeduplication(t *testing.T) {
	ctx := context.Background()

	testCases := []struct {
		name     string
		env      []string
		expected []string
	}{
		{
			name:     "empty_env",
			env:      []string{},
			expected: []string{},
		},
		{
			name:     "standard_system_vars_only",
			env:      []string{"PATH=/usr/bin", "USER=worker", "HOME=/home/worker", "LANG=en_US.UTF-8"},
			expected: []string{},
		},
		{
			name:     "lowercase_prefix_ignored",
			env:      []string{"offgrid_node=1", "offgrid_db=test.db"},
			expected: []string{},
		},
		{
			name: "offgrid_deduplication_and_sorting",
			env: []string{
				"OFFGRID_PROFILE=light",
				"OFFGRID_DB=/tmp/test.db",
				"OFFGRID_PROFILE=light",
				"OFFGRID_ADDR=:8443",
				"UNRELATED=secret",
			},
			expected: []string{"OFFGRID_ADDR", "OFFGRID_DB", "OFFGRID_PROFILE"},
		},
		{
			name:     "empty_value_preserved",
			env:      []string{"OFFGRID_DEBUG="},
			expected: []string{"OFFGRID_DEBUG"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			zipBytes, err := Build(ctx, Inputs{Env: tc.env})
			if err != nil {
				t.Fatalf("Build failed: %v", err)
			}
			report, err := extractReport(zipBytes)
			if err != nil {
				t.Fatalf("failed extracting report: %v", err)
			}
			if len(tc.expected) == 0 {
				if len(report.EnvNames) != 0 {
					t.Fatalf("expected empty EnvNames, got: %v", report.EnvNames)
				}
				return
			}
			if !reflect.DeepEqual(report.EnvNames, tc.expected) {
				t.Fatalf("EnvNames mismatch: got %v, want %v", report.EnvNames, tc.expected)
			}
		})
	}
}
