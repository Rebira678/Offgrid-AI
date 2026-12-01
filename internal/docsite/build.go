package docsite

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Page is one page of the site.
type Page struct {
	Slug  string `json:"slug"`  // output file name without .html
	Title string `json:"title"` // shown in the menu and the tab
	Src   string `json:"src"`   // Markdown file, relative to the repo root
}

// Config is docs/site/site.json.
type Config struct {
	Title   string `json:"title"`
	RepoURL string `json:"repo_url"` // for links to files that are not in the site, e.g. https://github.com/OWNER/REPO
	Branch  string `json:"branch"`   // default main
	Pages   []Page `json:"pages"`
}

// LoadConfig reads and checks a site description.
func LoadConfig(file string) (Config, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("docsite: %s: %w", file, err)
	}
	if err := validateConfig(&c, file); err != nil {
		return Config{}, err
	}
	return c, nil
}

func validateConfig(c *Config, source string) error {
	if c.Branch == "" {
		c.Branch = "main"
	}
	if strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("docsite: %s has an empty title", source)
	}
	seen := map[string]bool{}
	for _, p := range c.Pages {
		cleanSrc := path.Clean(filepath.ToSlash(p.Src))
		if p.Slug == "" || strings.ContainsAny(p.Slug, "/\\. ") || strings.TrimSpace(p.Title) == "" ||
			strings.TrimSpace(p.Src) == "" || cleanSrc == ".." || strings.HasPrefix(cleanSrc, "../") || path.IsAbs(cleanSrc) || seen[p.Slug] {
			return fmt.Errorf("docsite: bad or repeated page %+v", p)
		}
		seen[p.Slug] = true
	}
	if len(c.Pages) == 0 {
		return fmt.Errorf("docsite: %s lists no pages", source)
	}
	return nil
}

const css = `body{font:16px/1.6 system-ui,sans-serif;margin:0;color:#1b1f23;background:#fff}
nav{position:fixed;top:0;bottom:0;left:0;width:15rem;padding:1rem;background:#f4f6f8;overflow:auto;box-sizing:border-box}
nav a{display:block;padding:.2rem 0;color:#0b5cad;text-decoration:none}nav a.here{font-weight:600}
main{margin-left:15rem;max-width:52rem;padding:1rem 2rem 4rem}
pre{background:#f4f6f8;padding:.8rem;overflow:auto;border-radius:6px}code{font-family:ui-monospace,monospace;font-size:.92em}
table{border-collapse:collapse}td,th{border:1px solid #d0d7de;padding:.3rem .6rem;text-align:left}
blockquote{margin:1rem 0;padding:0 1rem;border-left:4px solid #d0d7de;color:#57606a}img{max-width:100%}
@media(max-width:700px){nav{position:static;width:auto}main{margin:0;padding:1rem}}
@media(prefers-color-scheme:dark){body{background:#0d1117;color:#e6edf3}nav,pre{background:#161b22}nav a,a{color:#58a6ff}td,th,blockquote{border-color:#30363d}}`

// Build writes the site into out. Links between site pages become .html links; images are copied; a link to any
// other file in the repo becomes a link to that file on the repository's website (or is left as it is when no
// repo_url is set, which a link check will report). Returns the pages written.
func Build(root string, cfg Config, out string) ([]string, error) {
	if err := validateConfig(&cfg, "config"); err != nil {
		return nil, err
	}
	bySrc := map[string]Page{}
	for _, p := range cfg.Pages {
		bySrc[path.Clean(filepath.ToSlash(p.Src))] = p
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	var written []string
	copied := map[string]bool{}
	for _, pg := range cfg.Pages {
		cleanSrc := path.Clean(filepath.ToSlash(pg.Src))
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(cleanSrc)))
		if err != nil {
			return nil, fmt.Errorf("docsite: page %q: %w", pg.Slug, err)
		}
		srcDir := path.Dir(cleanSrc)
		var imgErr error
		mapLink := func(t string) string {
			if t == "" || schemeRe.MatchString(t) || strings.HasPrefix(t, "//") {
				return t
			}
			if strings.HasPrefix(t, "#") {
				return "#" + strings.ToLower(t[1:])
			}
			p, frag, hasFrag := strings.Cut(t, "#")
			rel := path.Clean(path.Join(srcDir, p))
			suffix := ""
			if hasFrag {
				suffix = "#" + strings.ToLower(frag)
			}
			if sp, ok := bySrc[rel]; ok {
				return sp.Slug + ".html" + suffix
			}
			if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
				return t
			}
			lower := strings.ToLower(rel)
			for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp"} {
				if strings.HasSuffix(lower, ext) {
					if !copied[rel] {
						copied[rel] = true
						if err := copyFile(filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(out, "files", filepath.FromSlash(rel))); err != nil && imgErr == nil {
							imgErr = err
						}
					}
					return "files/" + rel
				}
			}
			if cfg.RepoURL != "" {
				kind := "blob"
				if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && fi.IsDir() {
					kind = "tree"
				}
				return strings.TrimSuffix(cfg.RepoURL, "/") + "/" + kind + "/" + cfg.Branch + "/" + rel + suffix
			}
			return t
		}
		body := Render(string(b), mapLink)
		if imgErr != nil {
			return nil, imgErr
		}
		var nav strings.Builder
		for _, p := range cfg.Pages {
			cls := ""
			if p.Slug == pg.Slug {
				cls = ` class="here"`
			}
			nav.WriteString(`<a href="` + p.Slug + `.html"` + cls + ">" + html.EscapeString(p.Title) + "</a>\n")
		}
		page := "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n<title>" +
			html.EscapeString(pg.Title+" · "+cfg.Title) + "</title><style>" + css + "</style></head><body>\n<nav><strong>" + html.EscapeString(cfg.Title) + "</strong>\n" +
			nav.String() + "</nav>\n<main>\n" + body + "</main></body></html>\n"
		name := filepath.Join(out, pg.Slug+".html")
		if err := os.WriteFile(name, []byte(page), 0o644); err != nil {
			return nil, err
		}
		written = append(written, pg.Slug+".html")
	}
	return written, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("docsite: image %s: %w", src, err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	o, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(o, in); err != nil {
		o.Close()
		return err
	}
	return o.Close()
}
