package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// API freeze (Day 59). Everything under /v1 may only grow (docs/api/versioning.md). This test pins every
// operation and every response/request property that existed at the beta; a later build may add more but may
// not remove or move any of them, and a /v1 operation may not be demoted to v0.

type frozenAPI struct {
	About      string              `json:"about"`
	Operations map[string]string   `json:"operations"` // "GET /v1/tasks" -> stability
	Properties map[string][]string `json:"properties"` // schema -> property names
}

func currentAPI(t testing.TB) frozenAPI {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]struct {
			Stability string `json:"x-stability"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	raw, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := frozenAPI{
		About:      "Operations and schema properties of the beta. /v1 only grows. See docs/freeze.md and docs/api/versioning.md.",
		Operations: map[string]string{}, Properties: map[string][]string{},
	}
	for p, ms := range doc.Paths {
		for m, op := range ms {
			um := upper(m)
			switch um {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
				out.Operations[um+" "+p] = op.Stability
			}
		}
	}
	for name, s := range doc.Components.Schemas {
		var props []string
		for k := range s.Properties {
			props = append(props, k)
		}
		sort.Strings(props)
		out.Properties[name] = props
	}
	return out
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// missingFromCurrent lists what the frozen manifest has and cur lacks, or has demoted.
func missingFromCurrent(fz, cur frozenAPI) []string {
	var bad []string
	for op, st := range fz.Operations {
		got, ok := cur.Operations[op]
		switch {
		case !ok:
			bad = append(bad, "operation removed: "+op)
		case st == "stable" && got != "stable":
			bad = append(bad, "operation no longer stable: "+op)
		}
	}
	for schema, props := range fz.Properties {
		curProps, ok := cur.Properties[schema]
		if !ok {
			bad = append(bad, "schema removed: "+schema)
			continue
		}
		have := map[string]bool{}
		for _, p := range curProps {
			have[p] = true
		}
		for _, p := range props {
			if !have[p] {
				bad = append(bad, "property removed: "+schema+"."+p)
			}
		}
	}
	sort.Strings(bad)
	return bad
}

func TestAPIIsFrozenForTheBeta(t *testing.T) {
	cur := currentAPI(t)
	path := filepath.Join("testdata", "freeze", "api.json")
	if os.Getenv("FREEZE_UPDATE") == "1" {
		b, _ := json.MarshalIndent(cur, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Skip("freeze file rewritten")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the freeze file is missing: %v", err)
	}
	var fz frozenAPI
	if err := json.Unmarshal(raw, &fz); err != nil {
		t.Fatal(err)
	}
	if len(fz.Operations) == 0 || len(fz.Properties) == 0 {
		t.Fatal("the freeze file pins nothing")
	}
	for _, b := range missingFromCurrent(fz, cur) {
		t.Error(b)
	}
}

func TestFreezeCheckCatchesRemovalAndDemotion(t *testing.T) {
	fz := frozenAPI{
		Operations: map[string]string{"GET /v1/a": "stable", "GET /v1/b": "stable", "GET /v0/c": "v0"},
		Properties: map[string][]string{"T": {"x", "y"}},
	}
	same := frozenAPI{Operations: map[string]string{"GET /v1/a": "stable", "GET /v1/b": "stable", "GET /v0/c": "v0", "GET /v1/new": "stable"},
		Properties: map[string][]string{"T": {"x", "y", "z"}}}
	if got := missingFromCurrent(fz, same); len(got) != 0 {
		t.Fatalf("growth must be allowed, got %v", got)
	}
	broken := frozenAPI{Operations: map[string]string{"GET /v1/a": "v0", "GET /v0/c": "v0"},
		Properties: map[string][]string{"T": {"x"}}}
	if got := missingFromCurrent(fz, broken); len(got) != 3 {
		t.Fatalf("want removal + demotion + property removal, got %v", got)
	}

	// Removing an entire schema (even one with empty properties) must be caught.
	fzEmpty := frozenAPI{Properties: map[string][]string{"Empty": {}}}
	if got := missingFromCurrent(fzEmpty, frozenAPI{Properties: map[string][]string{}}); len(got) != 1 || got[0] != "schema removed: Empty" {
		t.Fatalf("schema removal not caught: %v", got)
	}

	// Demoting stable -> "" (omitted x-stability) must be caught.
	demoted := frozenAPI{
		Operations: map[string]string{"GET /v1/a": "", "GET /v1/b": "stable", "GET /v0/c": "v0"},
		Properties: map[string][]string{"T": {"x", "y"}},
	}
	if got := missingFromCurrent(fz, demoted); len(got) != 1 || !strings.Contains(got[0], "no longer stable") {
		t.Fatalf("demotion to empty stability not caught: %v", got)
	}
}

func TestOpenAPISpecMeetsBetaInvariants(t *testing.T) {
	cur := currentAPI(t)
	for op, st := range cur.Operations {
		if strings.Contains(op, " /v1/") && st != "stable" {
			t.Errorf("/v1 operation %q has x-stability=%q, want stable", op, st)
		}
	}
	for schema, props := range cur.Properties {
		if len(props) == 0 {
			t.Errorf("schema %q has 0 properties", schema)
		}
	}
}
