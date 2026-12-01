package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Day 56: the commands in the documentation are tests. A fenced block whose info string is `offgrid-test` is run,
// one command per line, against two scratch databases. A line `# expect: TEXT` after a command requires TEXT in
// that command's output. A command ending in `&` is `offgrid sync serve`, started in the background on a free
// port; $PEER then holds its address. Variables: $A and $B (database files), $KEY (a sync key file), $PEER.

var (
	testBlockRe = regexp.MustCompile("(?s)```offgrid-test\n(.*?)```")
	varRefRe    = regexp.MustCompile(`\$([A-Z][A-Z0-9_]*)`)
	servingRe   = regexp.MustCompile(`serving on (http://\S+)`)
)

// splitArgs splits a command line the way a shell would for plain words and single or double quotes.
func splitArgs(line string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in, quote := false, rune(0)
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in %q", line)
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

type docRun struct {
	t       *testing.T
	vars    map[string]string
	cmds    int
	servers int
}

// runDoc runs every offgrid-test block in md and returns what went wrong.
func runDoc(t *testing.T, md string) (r *docRun, problems []string) {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "sync.key")
	if err := os.WriteFile(key, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OFFGRID_DB", "")
	t.Setenv("OFFGRID_SYNC_KEY", "")
	r = &docRun{t: t, vars: map[string]string{"A": filepath.Join(dir, "a.db"), "B": filepath.Join(dir, "b.db"), "KEY": key}}
	ctx, cancel := context.WithCancel(context.Background())
	var stops []chan struct{}
	defer func() {
		cancel()
		for _, c := range stops {
			select {
			case <-c:
			case <-time.After(10 * time.Second):
				problems = append(problems, "a background server did not stop")
			}
		}
	}()
	var lastOut string
	var lastCmd string
	for _, m := range testBlockRe.FindAllStringSubmatch(md, -1) {
		for _, line := range strings.Split(m[1], "\n") {
			line = strings.TrimSpace(line)
			switch {
			case line == "":
				continue
			case strings.HasPrefix(line, "# expect:"):
				want := strings.TrimSpace(strings.TrimPrefix(line, "# expect:"))
				if lastCmd == "" {
					problems = append(problems, "an expect line with no command before it: "+want)
				} else if !strings.Contains(lastOut, want) {
					problems = append(problems, fmt.Sprintf("%s\n  expected output to contain %q\n  got: %s", lastCmd, want, strings.TrimSpace(lastOut)))
				}
				continue
			case strings.HasPrefix(line, "#"):
				continue
			}
			bg := strings.HasSuffix(line, "&")
			line = strings.TrimSpace(strings.TrimSuffix(line, "&"))
			var unknownVar string
			line = varRefRe.ReplaceAllStringFunc(line, func(m string) string {
				if val, ok := r.vars[m[1:]]; ok {
					return val
				}
				unknownVar = m
				return m
			})
			if unknownVar != "" {
				problems = append(problems, "unknown variable "+unknownVar+" in: "+line)
				continue
			}
			args, err := splitArgs(line)
			if err != nil || len(args) < 2 || args[0] != "offgrid" {
				problems = append(problems, "not an offgrid command: "+line)
				continue
			}
			args = args[1:]
			r.cmds++
			lastCmd = "offgrid " + strings.Join(args, " ")
			if bg {
				if len(args) < 2 || args[0] != "sync" || args[1] != "serve" {
					problems = append(problems, "only `sync serve` can run in the background: "+line)
					continue
				}
				for i := range args {
					switch {
					case args[i] == "-addr" && i+1 < len(args):
						args[i+1] = "127.0.0.1:0"
					case strings.HasPrefix(args[i], "-addr="):
						args[i] = "-addr=127.0.0.1:0"
					}
				}
				var out, errb lockedBuf
				done := make(chan struct{})
				stops = append(stops, done)
				go func(a []string) {
					defer close(done)
					_ = cmdSyncServeContext(ctx, a, &out, &errb)
				}(args[2:])
				var addr string
				earlyExit := false
				for i := 0; i < 400 && addr == "" && !earlyExit; i++ {
					if mm := servingRe.FindStringSubmatch(out.String()); mm != nil {
						addr = mm[1]
						break
					}
					select {
					case <-done:
						earlyExit = true
					case <-time.After(25 * time.Millisecond):
					}
				}
				if addr == "" {
					problems = append(problems, "the server did not start: "+lastCmd+"\n"+errb.String())
					lastOut = errb.String()
					continue
				}
				r.vars["PEER"] = addr
				r.servers++
				lastOut = out.String()
				continue
			}
			code, out, errOut := runCLI(r.t, "", args...)
			lastOut = out + errOut
			if code != 0 {
				problems = append(problems, fmt.Sprintf("%s\n  exit %d: %s", lastCmd, code, strings.TrimSpace(lastOut)))
			}
		}
	}
	return r, problems
}

func TestDocumentedExamplesRun(t *testing.T) {
	files, _ := filepath.Glob("../../docs/site/*.md")
	ran := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "```offgrid-test") {
			continue
		}
		ran++
		t.Run(filepath.Base(f), func(t *testing.T) {
			r, problems := runDoc(t, string(b))
			for _, p := range problems {
				t.Error(p)
			}
			if r.cmds == 0 {
				t.Error("no commands ran")
			}
		})
	}
	if ran == 0 {
		t.Fatal("no documentation page has an offgrid-test block")
	}
}

func TestQuickstartKeepsItsTestedCommands(t *testing.T) {
	b, err := os.ReadFile("../../docs/site/quickstart.md")
	if err != nil {
		t.Fatal(err)
	}
	r, problems := runDoc(t, string(b))
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
	// If someone un-tags a block the page would still read well and nothing would test it. Pin the shape.
	if r.cmds < 8 || r.servers != 1 {
		t.Fatalf("the quickstart runs %d commands and %d server(s); it should run at least 8 and 1 (blocks lose their offgrid-test tag?)", r.cmds, r.servers)
	}
	for _, need := range []string{"sync serve", "sync once", "store info", "create_task", "update_task"} {
		if !strings.Contains(strings.Join(testBlockRe.FindAllString(string(b), -1), "\n"), need) {
			t.Errorf("no tested command uses %q", need)
		}
	}
}

func TestADocExampleThatIsWrongFails(t *testing.T) {
	for name, md := range map[string]string{
		"bad flag":       "```offgrid-test\noffgrid exec -nonsense x\n```",
		"wrong expect":   "```offgrid-test\noffgrid version\n# expect: this text is not there\n```",
		"unknown var":    "```offgrid-test\noffgrid exec -db $NOPE '{\"intent\":\"list_tasks\"}'\n```",
		"not offgrid":    "```offgrid-test\nrm -rf /\n```",
		"bg not serve":   "```offgrid-test\noffgrid version &\n```",
		"orphan expect":  "```offgrid-test\n# expect: x\n```",
		"unclosed quote": "```offgrid-test\noffgrid exec 'oops\n```",
	} {
		t.Run(name, func(t *testing.T) {
			if _, problems := runDoc(t, md); len(problems) == 0 {
				t.Fatal("a wrong example passed")
			}
		})
	}
	if _, problems := runDoc(t, "```offgrid-test\noffgrid version\n# expect: offgrid\n```"); len(problems) != 0 {
		t.Fatalf("a right example failed: %v", problems)
	}
}

func TestSplitArgs(t *testing.T) {
	got, err := splitArgs(`offgrid exec -db "a b.db" '{"x":"y z"}' ''`)
	want := []string{"offgrid", "exec", "-db", "a b.db", `{"x":"y z"}`, ""}
	if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%q %v", got, err)
	}
}
