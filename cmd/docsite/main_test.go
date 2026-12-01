package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsiteCLIUsageAndHelp(t *testing.T) {
	for _, helpArg := range []string{"help", "-h", "--help"} {
		var out, errb bytes.Buffer
		if code := run([]string{helpArg}, &out, &errb); code != 0 {
			t.Fatalf("%s returned code %d, err=%s", helpArg, code, errb.String())
		}
		if !strings.Contains(out.String(), "usage: docsite") {
			t.Fatalf("%s missing usage on stdout: %s", helpArg, out.String())
		}
	}

	for _, bad := range [][]string{
		nil,
		{"unknown"},
		{"check", "-unknown-flag"},
		{"build", "extra-arg"},
		{"check", "extra-arg"},
	} {
		var out, errb bytes.Buffer
		if code := run(bad, &out, &errb); code != 2 {
			t.Errorf("run(%v) = %d, want 2 (stderr=%s)", bad, code, errb.String())
		}
	}
}

func TestDocsiteCheckAndBuildCLI(t *testing.T) {
	root := t.TempDir()
	siteDir := filepath.Join(root, "docs", "site")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.md"), []byte("# Home\n\n[go](second.md)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "second.md"), []byte("# Second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `{"title":"Test Docs","pages":[{"slug":"index","title":"Home","src":"docs/site/index.md"},{"slug":"second","title":"Second","src":"docs/site/second.md"}]}`
	if err := os.WriteFile(filepath.Join(siteDir, "site.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer
	if code := run([]string{"check", "-root", root}, &out, &errb); code != 0 {
		t.Fatalf("check failed (%d): %s %s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "ok: links in 2 Markdown files resolve") {
		t.Fatalf("unexpected check stdout: %s", out.String())
	}

	outDir := filepath.Join(t.TempDir(), "built-site")
	out.Reset()
	errb.Reset()
	if code := run([]string{"build", "-root", root, "-out", outDir}, &out, &errb); code != 0 {
		t.Fatalf("build failed (%d): %s %s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "wrote 2 pages") {
		t.Fatalf("unexpected build stdout: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "index.html")); err != nil {
		t.Fatalf("missing built index.html: %v", err)
	}

	// Introduce a broken link and confirm exit code 1 with error details.
	if err := os.WriteFile(filepath.Join(siteDir, "second.md"), []byte("# Second\n\n[bad](nope.md)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"check", "-root", root}, &out, &errb); code != 1 {
		t.Fatalf("broken check returned %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "1 broken link(s)") {
		t.Fatalf("missing broken link count in stderr: %s", errb.String())
	}

	// Build with missing config returns exit 1.
	out.Reset()
	errb.Reset()
	if code := run([]string{"build", "-root", root, "-config", filepath.Join(root, "missing.json"), "-out", outDir}, &out, &errb); code != 1 {
		t.Fatalf("missing config build returned %d, want 1", code)
	}

	// Subcommand -h / --help returns exit 0 cleanly.
	for _, args := range [][]string{{"check", "-h"}, {"build", "--help"}} {
		out.Reset()
		errb.Reset()
		if code := run(args, &out, &errb); code != 0 {
			t.Errorf("%v returned %d, want 0", args, code)
		}
	}

	// Custom -config pointing to a page whose markdown source is missing returns exit 1.
	customCfg := filepath.Join(root, "custom.json")
	if err := os.WriteFile(customCfg, []byte(`{"title":"Custom","pages":[{"slug":"ghost","title":"Ghost","src":"missing.md"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"build", "-root", root, "-config", customCfg, "-out", outDir}, &out, &errb); code != 1 {
		t.Fatalf("missing markdown source build returned %d, want 1", code)
	}
}
