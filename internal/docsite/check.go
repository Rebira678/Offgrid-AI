package docsite

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Problem is one broken link.
type Problem struct {
	File, Target, Why string
	Line              int
}

func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", p.File, p.Line, p.Target, p.Why)
}

var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// Headings returns the anchors a Markdown file offers.
func Headings(md string) map[string]bool {
	out := map[string]bool{}
	seen := map[string]int{}
	inFence := false
	for _, l := range strings.Split(md, "\n") {
		if fenceRe.MatchString(l) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := headRe.FindStringSubmatch(l); m != nil {
			s := Slug(m[2])
			id := s
			if n := seen[s]; n > 0 {
				id = s + "-" + itoa(n)
			}
			seen[s]++
			out[id] = true
		}
	}
	return out
}

// CheckLinks checks every link and image in the given Markdown files (paths relative to root): the file it points
// to must exist inside root, and a #fragment into a Markdown file must be one of its headings. Links to other
// sites (anything with a scheme) are NOT checked: that needs the network, and a test that needs the network is a
// flaky test. Links inside code spans and code blocks are ignored.
func CheckLinks(root string, files []string) []Problem {
	var probs []Problem
	cache := map[string]map[string]bool{}
	anchors := func(rel string) (map[string]bool, bool) {
		if h, ok := cache[rel]; ok {
			return h, true
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, false
		}
		cache[rel] = Headings(string(b))
		return cache[rel], true
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			probs = append(probs, Problem{File: f, Why: err.Error()})
			continue
		}
		inFence := false
		for n, line := range strings.Split(string(b), "\n") {
			if fenceRe.MatchString(line) {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			line = codeRe.ReplaceAllString(line, "")
			for _, m := range linkRe.FindAllStringSubmatch(line, -1) {
				target := m[3]
				if target == "" || schemeRe.MatchString(target) || strings.HasPrefix(target, "//") {
					continue
				}
				pth, frag, _ := strings.Cut(target, "#")
				rel := f
				if pth != "" {
					rel = path.Clean(path.Join(path.Dir(f), pth))
				}
				if strings.HasPrefix(target, "../../actions/") || strings.HasPrefix(target, "../../issues") || strings.HasPrefix(target, "../../pulls") {
					continue // GitHub resolves these against the repository page; they are not files
				}
				if rel == ".." || strings.HasPrefix(rel, "../") {
					probs = append(probs, Problem{f, target, "points outside the repo", n + 1})
					continue
				}
				fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
				if err != nil {
					probs = append(probs, Problem{f, target, "no such file", n + 1})
					continue
				}
				if frag != "" && !fi.IsDir() && strings.HasSuffix(rel, ".md") {
					if h, ok := anchors(rel); ok && !h[strings.ToLower(frag)] {
						probs = append(probs, Problem{f, target, "no heading with that anchor in " + rel, n + 1})
					}
				}
			}
		}
	}
	sort.Slice(probs, func(i, j int) bool {
		if probs[i].File != probs[j].File {
			return probs[i].File < probs[j].File
		}
		return probs[i].Line < probs[j].Line
	})
	return probs
}

// MarkdownFiles lists the Markdown files the project keeps as documentation, relative to root.
func MarkdownFiles(root string) ([]string, error) {
	var out []string
	top, _ := filepath.Glob(filepath.Join(root, "*.md"))
	for _, t := range top {
		out = append(out, filepath.Base(t))
	}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}
