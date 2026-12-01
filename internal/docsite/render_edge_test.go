package docsite

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderSafeURLControlCharBypass(t *testing.T) {
	cases := []struct {
		name string
		md   string
	}{
		{"nul_control", "[x](\x01javascript:alert(1))"},
		{"del_control", "[x](\x7fjavascript:alert(1))"},
		{"mixed_case_data", "[x](JaVaScRiPt:alert(1))"},
		{"control_vbscript", "![img](\x0bvbscript:msgbox(1))"},
		{"control_in_data", "![img](\x02data:text/html,<script>)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Render(tc.md, nil)
			if strings.Contains(strings.ToLower(got), "javascript:") ||
				strings.Contains(strings.ToLower(got), "vbscript:") ||
				strings.Contains(strings.ToLower(got), "data:") {
				t.Fatalf("unsafe scheme survived in output: %s", got)
			}
			if !strings.Contains(got, `href="#"`) && !strings.Contains(got, `src="#"`) {
				t.Fatalf("expected sanitized '#' target, got: %s", got)
			}
		})
	}
}

func TestRenderManyCodeSpansAndNULBytes(t *testing.T) {
	// More than 26 inline code spans on one line plus literal NUL bytes must not collide or corrupt placeholders.
	var parts []string
	for i := 0; i < 40; i++ {
		parts = append(parts, fmt.Sprintf("`flag_%d`", i))
	}
	md := "Literal \x00A\x00 and flags: " + strings.Join(parts, " ")
	got := Render(md, nil)
	for i := 0; i < 40; i++ {
		want := fmt.Sprintf("<code>flag_%d</code>", i)
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in rendered output", want)
		}
	}
	if strings.Contains(got, "\x00") {
		t.Fatalf("rendered output contains raw NUL byte: %q", got)
	}
}

func TestRenderAdjacentAndBoundaryEmphasis(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"*a* *b*", "<p><em>a</em> <em>b</em></p>\n"},
		{"*a*,*b*", "<p><em>a</em>,<em>b</em></p>\n"},
		{"**strong** *em1* *em2*", "<p><strong>strong</strong> <em>em1</em> <em>em2</em></p>\n"},
		{"a*b*c and 2*3*4", "<p>a*b*c and 2*3*4</p>\n"},
		{"foo_bar*baz*qux", "<p>foo_bar*baz*qux</p>\n"},
		{"*unclosed star", "<p>*unclosed star</p>\n"},
		{"**unclosed bold", "<p>**unclosed bold</p>\n"},
		{"5 * 6 * 7", "<p>5 * 6 * 7</p>\n"},
	}
	for _, tc := range cases {
		got := Render(tc.in, nil)
		if got != tc.want {
			t.Errorf("Render(%q)\n  got:  %q\n  want: %q", tc.in, got, tc.want)
		}
	}
}

func TestFenceNestingAndCRLFConsistency(t *testing.T) {
	// Outer 4-backtick fence containing an inner 3-backtick block and a fake `# Heading` and broken link.
	md := "````markdown\r\n# Fake Heading\r\n```go\r\n[broken](missing.md)\r\n```\r\n````\r\n\r\n## Real Heading\r\n"

	h := Headings(md)
	if h["fake-heading"] {
		t.Fatalf("inner 3-backtick fence caused premature fence close in Headings: %v", h)
	}
	if !h["real-heading"] {
		t.Fatalf("missing real-heading in Headings: %v", h)
	}

	got := Render(md, nil)
	if strings.Contains(got, `<h1 id="fake-heading">`) {
		t.Fatalf("inner fence caused premature close in Render:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="real-heading">Real Heading</h2>`) {
		t.Fatalf("missing real heading after outer fence:\n%s", got)
	}

	// An unclosed fence at EOF must render without panic or infinite loop.
	unclosed := "```go\nfmt.Println(\"hi\")"
	out := Render(unclosed, nil)
	if !strings.Contains(out, "<pre><code class=\"language-go\">") {
		t.Fatalf("unclosed fence did not render code block: %s", out)
	}
}

func TestRenderParagraphBreaksAtHRAndTable(t *testing.T) {
	md := "First paragraph line.\n---\nNext line.\n| H1 | H2 |\n|---|---|\n| c1 | c2 |\n"
	got := Render(md, nil)
	for _, want := range []string{"<p>First paragraph line.</p>", "<hr>", "<p>Next line.</p>", "<table>", "<th>H1</th>", "<td>c1</td>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "First paragraph line. ---") {
		t.Fatalf("paragraph swallowed horizontal rule:\n%s", got)
	}
}

func TestSlugUnicodeAndInlineStripping(t *testing.T) {
	cases := map[string]string{
		"日本語 見出し":             "日本語-見出し",
		"Café & **Bistro**":   "café--bistro",
		"[Link](a.md) `flag`": "link-flag",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCellsEdgeCases(t *testing.T) {
	c1 := cells(`| left | right\|`)
	if len(c1) != 2 || c1[0] != "left" || c1[1] != "right|" {
		t.Fatalf("escaped trailing pipe failed: %q", c1)
	}
	c2 := cells("| `a|b` | `c|d` |")
	if len(c2) != 2 || c2[0] != "`a|b`" || c2[1] != "`c|d`" {
		t.Fatalf("pipes in code spans failed: %q", c2)
	}
	c3 := cells("no_outer | pipes")
	if len(c3) != 2 || c3[0] != "no_outer" || c3[1] != "pipes" {
		t.Fatalf("unframed row failed: %q", c3)
	}
}

func TestRenderAdversarialNoPanic(t *testing.T) {
	inputs := []string{
		"",
		"\n\n\n",
		strings.Repeat("[", 500) + strings.Repeat("]", 500),
		strings.Repeat("*", 500),
		strings.Repeat("`", 500),
		">>>\n> \x00\n---\n|",
		"| a |\n|---|\n",
		"- item\n  - nested\n1. ordered\n",
	}
	for _, in := range inputs {
		out := Render(in, func(target string) string { return target })
		_ = Headings(in)
		if strings.Contains(out, "<script") {
			t.Fatalf("unexpected script tag in %q", out)
		}
	}
}

func TestRenderLinkedImagesAndBalancedParenURLs(t *testing.T) {
	md := `[![ci](badge.png)](target.md) and [![Tests](https://img.shields.io/badge/Tests-Passing%20(980%2B)-brightgreen)](docs.md) and [wiki](https://en.wikipedia.org/wiki/Go_(programming_language))`
	got := Render(md, nil)
	for _, want := range []string{
		`<a href="target.md"><img src="badge.png" alt="ci"></a>`,
		`<a href="docs.md"><img src="https://img.shields.io/badge/Tests-Passing%20(980%2B)-brightgreen" alt="Tests"></a>`,
		`<a href="https://en.wikipedia.org/wiki/Go_(programming_language)">wiki</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	// XSS in either inner image or outer link of linked image must be stripped.
	xss := `[![ok](javascript:alert(1))](vbscript:bad())`
	sanitized := Render(xss, nil)
	if strings.Contains(strings.ToLower(sanitized), "javascript:") || strings.Contains(strings.ToLower(sanitized), "vbscript:") {
		t.Fatalf("unsafe scheme survived linked image: %s", sanitized)
	}

	if gotSlug := Slug("[![Badge](b.png)](x.md) Status"); gotSlug != "badge-status" {
		t.Fatalf("Slug linked image = %q, want badge-status", gotSlug)
	}
}

func TestRenderC1ControlXSSAndManyCodeSpansScale(t *testing.T) {
	// C1 control characters must be stripped when inspecting scheme.
	c1 := Render("[click](\u0085javascript:alert(1)) ![x](\u009bdata:text/html,boom)", nil)
	if strings.Contains(strings.ToLower(c1), "javascript:") || strings.Contains(strings.ToLower(c1), "data:") {
		t.Fatalf("C1 control scheme bypass: %s", c1)
	}

	// 250 code spans on one line exercise single-pass code restoration linearly.
	var parts []string
	for i := 0; i < 250; i++ {
		parts = append(parts, fmt.Sprintf("`c%d`", i))
	}
	got := Render(strings.Join(parts, " "), nil)
	for _, idx := range []int{0, 99, 100, 249} {
		want := fmt.Sprintf("<code>c%d</code>", idx)
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in output", want)
		}
	}
}

func TestRenderTildeFencesListsBlockquotesAndEmptyTables(t *testing.T) {
	md := strings.Join([]string{
		"## Trailing Hashes ##",
		"",
		"~~~yaml",
		"```not_a_fence_close",
		"key: val",
		"~~~",
		"",
		"> quote line 1",
		"> quote line 2",
		"",
		"* star item",
		"+ plus item",
		"1) paren ordered",
		"2. dot ordered",
		"",
		"| OnlyHeaderA | OnlyHeaderB |",
		"|:---|---:|",
	}, "\n")

	got := Render(md, nil)
	for _, want := range []string{
		`<h2 id="trailing-hashes">Trailing Hashes</h2>`,
		`<pre><code class="language-yaml">` + "```not_a_fence_close\nkey: val</code></pre>",
		`<blockquote><p>quote line 1 quote line 2</p></blockquote>`,
		`<ul>` + "\n" + `<li>star item</li>` + "\n" + `<li>plus item</li>` + "\n" + `</ul>`,
		`<ol>` + "\n" + `<li>paren ordered</li>` + "\n" + `<li>dot ordered</li>` + "\n" + `</ol>`,
		`<table>` + "\n" + `<thead><tr><th>OnlyHeaderA</th><th>OnlyHeaderB</th></tr></thead>` + "\n" + `<tbody>` + "\n" + `</tbody></table>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func BenchmarkRenderManyCodeSpans(b *testing.B) {
	var parts []string
	for i := 0; i < 150; i++ {
		parts = append(parts, fmt.Sprintf("`flag_%d`", i))
	}
	md := strings.Join(parts, " ")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Render(md, nil)
	}
}
