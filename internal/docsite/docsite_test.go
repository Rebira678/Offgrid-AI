package docsite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlugMatchesGitHub(t *testing.T) {
	for in, want := range map[string]string{
		"Day 11: Fault Injection & Chaos Testing (`netfault`)": "day-11-fault-injection--chaos-testing-netfault",
		"sync_stalled":             "sync_stalled",
		"What is it? (Really)":     "what-is-it-really",
		"Use [the link](x.md) now": "use-the-link-now",
		"**Bold** and `code`":      "bold-and-code",
		"Über cool":                "über-cool",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderBlocks(t *testing.T) {
	md := "# Title\n\nSome *em* and **strong** and `a<b` text with [a link](x.md#top).\n\n- one\n- two\n  more\n\n1. first\n2. second\n\n```bash\necho \"<hi>\"\n```\n\n| a | b |\n|---|---|\n| `x\\|y` | 2 |\n\n> quoted\n\n---\n"
	got := Render(md, nil)
	for _, want := range []string{`<h1 id="title">Title</h1>`, "<em>em</em>", "<strong>strong</strong>", "<code>a&lt;b</code>", `<a href="x.md#top">a link</a>`,
		"<li>one</li>", "<li>two more</li>", "<ol>", `<code class="language-bash">echo &#34;&lt;hi&gt;&#34;</code>`, "<th>a</th>", "<td><code>x|y</code></td>", "<blockquote>", "<hr>"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestRenderNeverInjectsMarkup(t *testing.T) {
	got := Render("# <script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[click](javascript:alert(1)) ![p](data:text/html;base64,AAAA) [ok](\"onmouseover=\"x)\n\n```\n</pre><script>\n```\n", nil)
	for _, bad := range []string{"<script", "<img src=x", "javascript:", "data:text", "</pre><script"} {
		if strings.Contains(got, bad) {
			t.Errorf("output contains %q:\n%s", bad, got)
		}
	}
}

func TestRepeatedHeadingsGetSuffixes(t *testing.T) {
	got := Render("## A\n\n## A\n\n## A\n", nil)
	for _, id := range []string{`id="a"`, `id="a-1"`, `id="a-2"`} {
		if !strings.Contains(got, id) {
			t.Errorf("missing %s: %s", id, got)
		}
	}
	h := Headings("## A\n\n## A\n\n```\n## not a heading\n```\n")
	if !h["a"] || !h["a-1"] || h["not-a-heading"] {
		t.Fatalf("%v", h)
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLinks(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.md", "# A\n\n## Sub heading\n\n[ok](b.md) [ok2](b.md#there) [self](#sub-heading) [dir](docs/) [img](pic.png)\n"+
		"[missing](nope.md)\n[badanchor](b.md#not-there)\n[badself](#nowhere)\n[out](../x.md)\n[web](https://example.com/x) [mail](mailto:a@b.c)\n"+
		"`[incode](nope2.md)`\n\n```\n[infence](nope3.md)\n```\n[gh](../../actions/workflows/ci.yml)\n")
	write(t, root, "b.md", "# B\n\n## There\n")
	write(t, root, "docs/c.md", "[up](../a.md#a) [bad](../zzz.md)\n")
	write(t, root, "pic.png", "x")
	probs := CheckLinks(root, []string{"a.md", "docs/c.md"})
	got := map[string]bool{}
	for _, p := range probs {
		got[p.File+" "+p.Target] = true
	}
	for _, want := range []string{"a.md nope.md", "a.md b.md#not-there", "a.md #nowhere", "a.md ../x.md", "docs/c.md ../zzz.md"} {
		if !got[want] {
			t.Errorf("not reported: %s", want)
		}
	}
	if len(probs) != 5 {
		t.Errorf("%d problems, want 5: %v", len(probs), probs)
	}
	for _, p := range probs {
		if p.Line == 0 {
			t.Errorf("no line number: %v", p)
		}
	}
}

func TestBuildRewritesLinksAndCopiesImages(t *testing.T) {
	root := t.TempDir()
	write(t, root, "docs/site/one.md", "# One\n\n[two](two.md#x) [arch](../../ARCH.md#top) [dir](../../cmd) ![pic](../pic.png) [web](https://e.com)\n")
	write(t, root, "docs/site/two.md", "# Two\n\n## X\n")
	write(t, root, "ARCH.md", "# Arch\n")
	write(t, root, "cmd/main.go", "package main")
	write(t, root, "docs/pic.png", "PNG")
	cfg := Config{Title: "T <x>", RepoURL: "https://github.com/o/r", Branch: "main", Pages: []Page{{"one", "One", "docs/site/one.md"}, {"two", "Two", "docs/site/two.md"}}}
	out := filepath.Join(t.TempDir(), "site")
	pages, err := Build(root, cfg, out)
	if err != nil || len(pages) != 2 {
		t.Fatal(pages, err)
	}
	b, _ := os.ReadFile(filepath.Join(out, "one.html"))
	s := string(b)
	for _, want := range []string{`href="two.html#x"`, `href="https://github.com/o/r/blob/main/ARCH.md#top"`, `href="https://github.com/o/r/tree/main/cmd"`,
		`src="files/docs/pic.png"`, `href="https://e.com"`, `<a href="one.html" class="here">One</a>`, "T &lt;x&gt;", "<!doctype html>", "viewport"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "files", "docs", "pic.png")); err != nil {
		t.Error("image not copied")
	}
	// A page that does not exist is an error, not a silent gap.
	cfg.Pages = append(cfg.Pages, Page{"gone", "Gone", "nope.md"})
	if _, err := Build(root, cfg, t.TempDir()); err == nil {
		t.Error("missing page accepted")
	}
}

func TestLoadConfigRejectsBadSites(t *testing.T) {
	d := t.TempDir()
	for name, body := range map[string]string{
		"empty":    `{"title":"t","pages":[]}`,
		"dup":      `{"title":"t","pages":[{"slug":"a","title":"A","src":"a.md"},{"slug":"a","title":"B","src":"b.md"}]}`,
		"slash":    `{"title":"t","pages":[{"slug":"a/b","title":"A","src":"a.md"}]}`,
		"no title": `{"title":"t","pages":[{"slug":"a","title":"","src":"a.md"}]}`,
		"not json": `{`,
	} {
		write(t, d, name+".json", body)
		if _, err := LoadConfig(filepath.Join(d, name+".json")); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// The repo's own docs: this is the check CI runs.
func TestRepoLinksResolve(t *testing.T) {
	root := "../.."
	files, err := MarkdownFiles(root)
	if err != nil || len(files) < 50 {
		t.Fatalf("found %d markdown files (%v): is the test running from the repo?", len(files), err)
	}
	for _, p := range CheckLinks(root, files) {
		t.Error(p)
	}
}

func TestSiteConfigCoversEveryPageAndBuilds(t *testing.T) {
	root := "../.."
	cfg, err := LoadConfig(filepath.Join(root, "docs", "site", "site.json"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, p := range cfg.Pages {
		listed[filepath.ToSlash(filepath.Clean(p.Src))] = true
		if _, err := os.Stat(filepath.Join(root, p.Src)); err != nil {
			t.Errorf("page %s: %v", p.Slug, err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(root, "docs", "site", "*.md"))
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		if !listed[filepath.ToSlash(rel)] {
			t.Errorf("%s is in docs/site but not in site.json, so it would never be published", rel)
		}
	}
	for _, need := range []string{"install", "concepts", "security", "troubleshooting", "api", "quickstart"} {
		found := false
		for _, p := range cfg.Pages {
			found = found || p.Slug == need
		}
		if !found {
			t.Errorf("the roadmap names a %q page; site.json has none", need)
		}
	}
	out := t.TempDir()
	if _, err := Build(root, cfg, out); err != nil {
		t.Fatal(err)
	}
	// No site page may link to a .md file or leave a relative path that does not exist in the output.
	for _, p := range cfg.Pages {
		b, _ := os.ReadFile(filepath.Join(out, p.Slug+".html"))
		for _, m := range strings.Split(string(b), `href="`)[1:] {
			h := m[:strings.Index(m, `"`)]
			if strings.HasPrefix(h, "http") || strings.HasPrefix(h, "#") {
				continue
			}
			file, _, _ := strings.Cut(h, "#")
			if _, err := os.Stat(filepath.Join(out, file)); err != nil {
				t.Errorf("%s.html links to %q, which is not in the site", p.Slug, h)
			}
		}
	}
}

func TestLinkToAnExistingFileOutsideTheRepoIsStillAProblem(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	write(t, root, "a.md", "[out](../secret.md)\n")
	write(t, parent, "secret.md", "# s\n")
	probs := CheckLinks(root, []string{"a.md"})
	if len(probs) != 1 || !strings.Contains(probs[0].Why, "outside") {
		t.Fatalf("%v", probs)
	}
}
