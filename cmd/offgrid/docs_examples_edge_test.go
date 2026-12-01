package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSplitArgsEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    []string
		wantErr bool
	}{
		{name: "empty", in: "   \t  ", want: nil},
		{name: "mixed_quotes", in: `offgrid exec -db foo"bar baz"qux '{"a":1}'`, want: []string{"offgrid", "exec", "-db", "foobar bazqux", `{"a":1}`}},
		{name: "empty_quotes", in: `"" '' a`, want: []string{"", "", "a"}},
		{name: "tabs_between_args", in: "offgrid\tversion\t\t-json", want: []string{"offgrid", "version", "-json"}},
		{name: "unterminated_single", in: "offgrid exec 'open", wantErr: true},
		{name: "unterminated_double", in: `offgrid exec "open`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := splitArgs(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %v", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDocExamplesVarPrefixAndEarlyServerExit(t *testing.T) {
	// Prefix variable $A_UNKNOWN must NOT partially expand $A.
	md := "```offgrid-test\noffgrid store info -db $A_UNKNOWN\n```"
	if _, probs := runDoc(t, md); len(probs) == 0 || !strings.Contains(probs[0], "$A_UNKNOWN") {
		t.Fatalf("expected unknown variable $A_UNKNOWN error, got: %v", probs)
	}

	// Comments and blank lines inside offgrid-test block are skipped cleanly.
	mdComments := "```offgrid-test\n# just a comment\n\noffgrid version\n# expect: offgrid\n```"
	r, probs := runDoc(t, mdComments)
	if len(probs) != 0 || r.cmds != 1 {
		t.Fatalf("unexpected result for comment test: cmds=%d probs=%v", r.cmds, probs)
	}

	// Background server with invalid flags must fail fast (< 2s), not hang for full timeout.
	start := time.Now()
	mdBadBg := "```offgrid-test\noffgrid sync serve -nonsense-flag &\n```"
	if _, probs := runDoc(t, mdBadBg); len(probs) == 0 || !strings.Contains(probs[0], "did not start") {
		t.Fatalf("expected early failure for bad background serve, got: %v", probs)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("broken background server took too long to report failure: %v", elapsed)
	}

	// Background server using `-addr=127.0.0.1:7878` flag syntax must still bind to ephemeral :0 and resolve $PEER.
	mdEq := "```offgrid-test\noffgrid sync serve -create -db $A -addr=127.0.0.1:7878 -key-file $KEY &\noffgrid sync once -create -db $B -peer $PEER -key-file $KEY\n```"
	rEq, probsEq := runDoc(t, mdEq)
	if len(probsEq) != 0 || rEq.servers != 1 || strings.HasSuffix(rEq.vars["PEER"], ":7878") {
		t.Fatalf("-addr= form failed: peer=%q probs=%v", rEq.vars["PEER"], probsEq)
	}
}

func TestDocExamplesMultiExpectAndJSONHashPreservation(t *testing.T) {
	md := strings.Join([]string{
		"```offgrid-test",
		`offgrid exec -db $A '{"intent":"create_task","title":"Inspect pump #42","priority":"high"}'`,
		"# expect: Created T1",
		`offgrid exec -db $A '{"intent":"list_tasks"}'`,
		"# expect: T1",
		"# expect: Inspect pump #42",
		"```",
	}, "\n")
	r, probs := runDoc(t, md)
	if len(probs) != 0 || r.cmds != 2 {
		t.Fatalf("multi-expect / JSON hash test failed: cmds=%d probs=%v", r.cmds, probs)
	}

	// Second expect failing after a passing first expect must still report a problem.
	mdPartial := "```offgrid-test\noffgrid version\n# expect: offgrid\n# expect: missing_second_line\n```"
	if _, probs := runDoc(t, mdPartial); len(probs) != 1 || !strings.Contains(probs[0], "missing_second_line") {
		t.Fatalf("expected failure on second expect mismatch, got: %v", probs)
	}
}
