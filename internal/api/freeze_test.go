package api

import (
	"encoding/json"
	"os"
	"sort"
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

