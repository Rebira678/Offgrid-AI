package docsite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckLinksNestedFenceAndMissingDocsDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "# Top\n\n````markdown\n# Inner\n```bash\n[broken](missing.md)\n```\n````\n\n[ok](#Top)\n")
	files, err := MarkdownFiles(root)
	if err != nil {
		t.Fatalf("MarkdownFiles without docs dir failed: %v", err)
	}
	if len(files) != 1 || files[0] != "README.md" {
		t.Fatalf("unexpected files: %v", files)
	}
	if probs := CheckLinks(root, files); len(probs) != 0 {
		t.Fatalf("expected 0 problems inside nested fence / mixed-case self anchor, got: %v", probs)
	}
}

func TestBuildPreventsImageTraversalAndLowercasesAnchors(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	// Secret image outside the repo root
	write(t, parent, "secret.png", "SECRET")
	write(t, root, "docs/site/a.md", "# Page A\n\n## MixedCaseAnchor\n\n[self](#MixedCaseAnchor) [toB](b.md#UpperTarget) ![bad](../../../secret.png)\n")
	write(t, root, "docs/site/b.md", "# Page B\n\n## UpperTarget\n")

	cfg := Config{
		Title:   "Docs",
		RepoURL: "https://github.com/o/r",
		Pages: []Page{
			{Slug: "a", Title: "A", Src: "docs/site/a.md"},
			{Slug: "b", Title: "B", Src: "docs/site/b.md"},
		},
	}
	out := filepath.Join(t.TempDir(), "site")
	if _, err := Build(root, cfg, out); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	b, err := os.ReadFile(filepath.Join(out, "a.html"))
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(b)
	if !strings.Contains(htmlStr, `href="#mixedcaseanchor"`) {
		t.Errorf("self anchor was not lowercased to match id: %s", htmlStr)
	}
	if !strings.Contains(htmlStr, `href="b.html#uppertarget"`) {
		t.Errorf("cross-page anchor was not lowercased to match id: %s", htmlStr)
	}
	if strings.Contains(htmlStr, "files/../secret.png") {
		t.Errorf("image path traversal leaked into files/: %s", htmlStr)
	}
	if _, err := os.Stat(filepath.Join(out, "secret.png")); err == nil {
		t.Fatalf("traversal wrote secret.png into output root")
	}
}

func TestLoadConfigEdgeRejections(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"empty_site_title": `{"title":"   ","pages":[{"slug":"a","title":"A","src":"a.md"}]}`,
		"whitespace_title": `{"title":"Docs","pages":[{"slug":"a","title":"  ","src":"a.md"}]}`,
		"traversal_src":    `{"title":"Docs","pages":[{"slug":"a","title":"A","src":"../a.md"}]}`,
		"abs_src":          `{"title":"Docs","pages":[{"slug":"a","title":"A","src":"/etc/passwd"}]}`,
		"space_slug":       `{"title":"Docs","pages":[{"slug":"a b","title":"A","src":"a.md"}]}`,
		"dot_slug":         `{"title":"Docs","pages":[{"slug":"a.b","title":"A","src":"a.md"}]}`,
		"backslash_slug":   `{"title":"Docs","pages":[{"slug":"a\\b","title":"A","src":"a.md"}]}`,
		"empty_src":        `{"title":"Docs","pages":[{"slug":"a","title":"A","src":"   "}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".json")
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadConfig(p); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}

	// Default branch falls back to "main"
	valid := filepath.Join(dir, "ok.json")
	if err := os.WriteFile(valid, []byte(`{"title":"Docs","pages":[{"slug":"a","title":"A","src":"a.md"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(valid)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Branch != "main" {
		t.Fatalf("expected default branch main, got %q", cfg.Branch)
	}
}

func TestMarkdownFilesMissingRootErrors(t *testing.T) {
	if _, err := MarkdownFiles(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Fatal("expected error for nonexistent root")
	}
}

func TestSiteHTMLImagesAndSameSiteAnchorsResolve(t *testing.T) {
	root := "../.."
	cfg, err := LoadConfig(filepath.Join(root, "docs", "site", "site.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if _, err := Build(root, cfg, out); err != nil {
		t.Fatal(err)
	}
	htmlBySlug := map[string]string{}
	for _, p := range cfg.Pages {
		b, err := os.ReadFile(filepath.Join(out, p.Slug+".html"))
		if err != nil {
			t.Fatal(err)
		}
		htmlBySlug[p.Slug] = string(b)
	}
	for slug, doc := range htmlBySlug {
		for _, m := range strings.Split(doc, `src="`)[1:] {
			src := m[:strings.Index(m, `"`)]
			if strings.HasPrefix(src, "http") {
				continue
			}
			if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(src))); err != nil {
				t.Errorf("%s.html image src=%q missing from output: %v", slug, src, err)
			}
		}
		for _, m := range strings.Split(doc, `href="`)[1:] {
			h := m[:strings.Index(m, `"`)]
			if strings.HasPrefix(h, "http") || h == "#" {
				continue
			}
			file, frag, hasFrag := strings.Cut(h, "#")
			targetDoc := doc
			if file != "" {
				targetSlug := strings.TrimSuffix(file, ".html")
				td, ok := htmlBySlug[targetSlug]
				if !ok {
					t.Errorf("%s.html links to missing page %q", slug, h)
					continue
				}
				targetDoc = td
			}
			if hasFrag && frag != "" && !strings.Contains(targetDoc, `id="`+frag+`"`) {
				t.Errorf("%s.html links to %q, but id=%q does not exist in target HTML", slug, h, frag)
			}
		}
	}
}

func TestCheckLinksLinkedImagesAndBalancedParens(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.md", "# A\n\n"+
		"[![ok](pic.png)](foo_(1).MD#Sec)\n"+
		"[![badouter](pic.png)](missing_outer.md)\n"+
		"[![badinner](missing.png)](a.md)\n"+
		"[![parenshield](https://img.shields.io/badge/Tests-Passing%20(980%2B)-brightgreen)](missing_shield_target.md)\n")
	write(t, root, "pic.png", "PNG")
	write(t, root, "foo_(1).MD", "# Foo\n\n## Sec\n")

	probs := CheckLinks(root, []string{"a.md"})
	got := map[string]bool{}
	for _, p := range probs {
		got[p.Target] = true
	}
	for _, want := range []string{"missing_outer.md", "missing.png", "missing_shield_target.md"} {
		if !got[want] {
			t.Errorf("broken linked-image target %q was not reported: %v", want, probs)
		}
	}
	if len(probs) != 3 {
		t.Fatalf("expected 3 broken links, got %d: %v", len(probs), probs)
	}
}

func TestBuildRejectsDirectInvalidConfig(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.md", "# A\n")
	out := t.TempDir()
	badConfigs := []Config{
		{Title: "", Pages: []Page{{Slug: "a", Title: "A", Src: "a.md"}}},
		{Title: "T", Pages: nil},
		{Title: "T", Pages: []Page{{Slug: "../escape", Title: "A", Src: "a.md"}}},
		{Title: "T", Pages: []Page{{Slug: "a", Title: "A", Src: "../outside.md"}}},
	}
	for i, cfg := range badConfigs {
		if _, err := Build(root, cfg, out); err == nil {
			t.Errorf("badConfig[%d] unexpectedly succeeded", i)
		}
	}
}

func TestBuildCopiesWebpDeduplicatesAndSortsProblems(t *testing.T) {
	root := t.TempDir()
	write(t, root, "docs/site/one.md", "# One\n\n![w](img.webp) ![w2](img.webp) [same](#one)\n")
	write(t, root, "docs/site/two.md", "# Two\n\n[shared](img.webp) [dup](one.md#one)\n")
	write(t, root, "docs/site/img.webp", "WEBP")
	out := filepath.Join(t.TempDir(), "site")
	cfg := Config{
		Title: "T",
		Pages: []Page{
			{Slug: "one", Title: "One", Src: "docs/site/./one.md"},
			{Slug: "two", Title: "Two", Src: "docs/site/two.md"},
		},
	}
	pages, err := Build(root, cfg, out)
	if err != nil || len(pages) != 2 {
		t.Fatalf("Build failed: pages=%v err=%v", pages, err)
	}
	if _, err := os.Stat(filepath.Join(out, "files", "docs", "site", "img.webp")); err != nil {
		t.Fatalf("webp asset not copied: %v", err)
	}

	// Verify Problem sorting across multiple files and missing explicit files.
	write(t, root, "z.md", "\n\n[m2](nope2.md)\n[m1](nope1.md)\n")
	write(t, root, "a.md", "[a1](nope0.md)\n")
	probs := CheckLinks(root, []string{"z.md", "a.md", "missing_explicit.md"})
	if len(probs) != 4 {
		t.Fatalf("expected 4 problems, got %d: %v", len(probs), probs)
	}
	if probs[0].File != "a.md" || probs[1].File != "missing_explicit.md" || probs[2].File != "z.md" || probs[2].Line > probs[3].Line {
		t.Fatalf("problems not deterministically sorted: %v", probs)
	}
}
