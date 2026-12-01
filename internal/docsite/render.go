// Package docsite turns the repo's Markdown into a small static site and checks that its links work.
//
// It supports the Markdown subset these docs use: headings, paragraphs, bullet and numbered lists (one level),
// fenced code, tables, block quotes, rules, and inline code, bold, emphasis, links and images. Everything else is
// shown as text, and every piece of text is HTML-escaped, so a document can never inject markup. It has no
// dependencies. Reference-style links and raw HTML are not supported, and the link checker does not look at them.
package docsite

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	headRe    = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	ulRe      = regexp.MustCompile(`^\s{0,3}[-*+]\s+(.*)$`)
	olRe      = regexp.MustCompile(`^\s{0,3}\d+[.)]\s+(.*)$`)
	hrRe      = regexp.MustCompile(`^\s{0,3}(?:-{3,}|\*{3,}|_{3,})\s*$`)
	tblSep    = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	linkRe    = regexp.MustCompile(`(!?)\[([^\]]*)\]\(((?:[^()\s]|\([^()\s]*\))*)(?:\s+"[^"]*")?\)`)
	imgLinkRe = regexp.MustCompile(`\[!\[([^\]]*)\]\(((?:[^()\s]|\([^()\s]*\))*)(?:\s+"[^"]*")?\)\]\(((?:[^()\s]|\([^()\s]*\))*)(?:\s+"[^"]*")?\)`)
	codeRe    = regexp.MustCompile("`([^`]+)`")
	boldRe    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	fenceRe   = regexp.MustCompile("^\\s{0,3}(```+|~~~+)\\s*(\\S*)")
)

// Slug is the anchor GitHub gives a heading: lower case, punctuation dropped, spaces to hyphens.
func Slug(heading string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(StripInline(heading)) {
		switch {
		case r == ' ' || r == '-':
			sb.WriteRune('-')
		case r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127 && isLetterOrNumber(r):
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func isLetterOrNumber(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// StripInline removes the inline markup from a heading's text, leaving what is shown.
func StripInline(s string) string {
	s = imgLinkRe.ReplaceAllString(s, "$1")
	s = linkRe.ReplaceAllString(s, "$2")
	s = codeRe.ReplaceAllString(s, "$1")
	s = boldRe.ReplaceAllString(s, "$1")
	return strings.ReplaceAll(s, "*", "")
}

// LinkMap rewrites a link target found in a document. It returns the new target.
type LinkMap func(target string) string

// Render converts Markdown to an HTML fragment. mapLink may be nil. Headings get id attributes that match Slug,
// with -1, -2 added to repeats as GitHub does.
func Render(md string, mapLink LinkMap) string {
	r := &renderer{mapLink: mapLink, seen: map[string]int{}}
	r.run(strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n"))
	return r.sb.String()
}

type renderer struct {
	sb      strings.Builder
	mapLink LinkMap
	seen    map[string]int
}

func (r *renderer) inline(s string) string {
	// Guard sentinel placeholders against raw NUL bytes in input, then protect code spans.
	s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	var codes []string
	s = codeRe.ReplaceAllStringFunc(s, func(m string) string {
		codes = append(codes, "<code>"+html.EscapeString(m[1:len(m)-1])+"</code>")
		return "\x00" + strconv.Itoa(len(codes)-1) + "\x00"
	})
	var out strings.Builder
	for pos := 0; pos < len(s); {
		sub := s[pos:]
		locImg := imgLinkRe.FindStringSubmatchIndex(sub)
		locStd := linkRe.FindStringSubmatchIndex(sub)
		if locImg == nil && locStd == nil {
			out.WriteString(r.emph(html.EscapeString(sub)))
			break
		}
		if locImg != nil && (locStd == nil || locImg[0] <= locStd[0]) {
			out.WriteString(r.emph(html.EscapeString(sub[:locImg[0]])))
			alt, imgTarget, hrefTarget := sub[locImg[2]:locImg[3]], sub[locImg[4]:locImg[5]], sub[locImg[6]:locImg[7]]
			if r.mapLink != nil {
				imgTarget = r.mapLink(imgTarget)
				hrefTarget = r.mapLink(hrefTarget)
			}
			out.WriteString(`<a href="` + html.EscapeString(safeURL(hrefTarget)) + `"><img src="` + html.EscapeString(safeURL(imgTarget)) + `" alt="` + html.EscapeString(alt) + `"></a>`)
			pos += locImg[1]
			continue
		}
		out.WriteString(r.emph(html.EscapeString(sub[:locStd[0]])))
		bang, text, target := sub[locStd[2]:locStd[3]], sub[locStd[4]:locStd[5]], sub[locStd[6]:locStd[7]]
		if r.mapLink != nil {
			target = r.mapLink(target)
		}
		if bang == "!" {
			out.WriteString(`<img src="` + html.EscapeString(safeURL(target)) + `" alt="` + html.EscapeString(text) + `">`)
		} else {
			out.WriteString(`<a href="` + html.EscapeString(safeURL(target)) + `">` + r.emph(html.EscapeString(text)) + `</a>`)
		}
		pos += locStd[1]
	}
	res := out.String()
	if len(codes) == 0 {
		return res
	}
	return restoreCodeSpans(res, codes)
}

func restoreCodeSpans(res string, codes []string) string {
	var final strings.Builder
	final.Grow(len(res))
	for i := 0; i < len(res); {
		if res[i] == '\x00' {
			if end := strings.IndexByte(res[i+1:], '\x00'); end > 0 {
				if idx, err := strconv.Atoi(res[i+1 : i+1+end]); err == nil && idx >= 0 && idx < len(codes) {
					final.WriteString(codes[idx])
					i += end + 2
					continue
				}
			}
		}
		final.WriteByte(res[i])
		i++
	}
	return final.String()
}

// safeURL keeps javascript: and other script-bearing schemes out of links, including C0/C1 control-char obfuscation.
func safeURL(u string) string {
	var norm strings.Builder
	for _, r := range u {
		if r <= 0x20 || (r >= 0x7f && r <= 0x9f) {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		norm.WriteRune(r)
	}
	l := norm.String()
	for _, bad := range []string{"javascript:", "data:", "vbscript:"} {
		if strings.HasPrefix(l, bad) {
			return "#"
		}
	}
	return u
}

func isWordOrStar(b byte) bool {
	return b == '*' || b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func (r *renderer) emph(s string) string {
	s = boldRe.ReplaceAllString(s, "<strong>$1</strong>")
	var out strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '*' {
			out.WriteByte(s[i])
			i++
			continue
		}
		if (i > 0 && isWordOrStar(s[i-1])) || i+1 >= len(s) || s[i+1] == '*' || s[i+1] == ' ' || s[i+1] == '\t' {
			out.WriteByte(s[i])
			i++
			continue
		}
		end := -1
		for j := i + 1; j < len(s); j++ {
			if s[j] == '*' {
				if j+1 == len(s) || !isWordOrStar(s[j+1]) {
					end = j
				}
				break
			}
		}
		if end < 0 {
			out.WriteByte(s[i])
			i++
			continue
		}
		out.WriteString("<em>")
		out.WriteString(s[i+1 : end])
		out.WriteString("</em>")
		i = end + 1
	}
	return out.String()
}

func isClosingFence(line, fence string) bool {
	if fence == "" {
		return false
	}
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 || (spaces < len(line) && line[spaces] == '\t') {
		return false
	}
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < len(fence) {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != fence[0] {
			return false
		}
	}
	return true
}

func isTableStart(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") && tblSep.MatchString(lines[i+1])
}

func (r *renderer) run(lines []string) {
	for i := 0; i < len(lines); {
		l := lines[i]
		switch {
		case strings.TrimSpace(l) == "":
			i++
		case fenceRe.MatchString(l):
			m := fenceRe.FindStringSubmatch(l)
			fence, lang := m[1], m[2]
			i++
			var code []string
			for i < len(lines) && !isClosingFence(lines[i], fence) {
				code = append(code, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			cls := ""
			if lang != "" {
				cls = ` class="language-` + html.EscapeString(lang) + `"`
			}
			r.sb.WriteString("<pre><code" + cls + ">" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>\n")
		case headRe.MatchString(l):
			m := headRe.FindStringSubmatch(l)
			slug := Slug(m[2])
			id := slug
			if n := r.seen[slug]; n > 0 {
				id = slug + "-" + strconv.Itoa(n)
			}
			r.seen[slug]++
			lv := strconv.Itoa(len(m[1]))
			r.sb.WriteString("<h" + lv + ` id="` + html.EscapeString(id) + `">` + r.inline(m[2]) + "</h" + lv + ">\n")
			i++
		case hrRe.MatchString(l):
			r.sb.WriteString("<hr>\n")
			i++
		case strings.HasPrefix(strings.TrimSpace(l), ">"):
			var q []string
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
				q = append(q, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">")))
				i++
			}
			r.sb.WriteString("<blockquote><p>" + r.inline(strings.Join(q, " ")) + "</p></blockquote>\n")
		case ulRe.MatchString(l) || olRe.MatchString(l):
			tag, re := "ul", ulRe
			if olRe.MatchString(l) {
				tag, re = "ol", olRe
			}
			r.sb.WriteString("<" + tag + ">\n")
			for i < len(lines) && (re.MatchString(lines[i]) || (strings.HasPrefix(lines[i], "  ") && strings.TrimSpace(lines[i]) != "" && !ulRe.MatchString(lines[i]) && !olRe.MatchString(lines[i]))) {
				if m := re.FindStringSubmatch(lines[i]); m != nil {
					item := m[1]
					i++
					for i < len(lines) && strings.HasPrefix(lines[i], "  ") && strings.TrimSpace(lines[i]) != "" && !ulRe.MatchString(lines[i]) && !olRe.MatchString(lines[i]) {
						item += " " + strings.TrimSpace(lines[i])
						i++
					}
					r.sb.WriteString("<li>" + r.inline(item) + "</li>\n")
				} else {
					i++
				}
			}
			r.sb.WriteString("</" + tag + ">\n")
		case isTableStart(lines, i):
			head := cells(l)
			i += 2
			r.sb.WriteString("<table>\n<thead><tr>")
			for _, c := range head {
				r.sb.WriteString("<th>" + r.inline(c) + "</th>")
			}
			r.sb.WriteString("</tr></thead>\n<tbody>\n")
			for i < len(lines) && strings.Contains(lines[i], "|") && strings.TrimSpace(lines[i]) != "" {
				r.sb.WriteString("<tr>")
				for _, c := range cells(lines[i]) {
					r.sb.WriteString("<td>" + r.inline(c) + "</td>")
				}
				r.sb.WriteString("</tr>\n")
				i++
			}
			r.sb.WriteString("</tbody></table>\n")
		default:
			var p []string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && !fenceRe.MatchString(lines[i]) && !headRe.MatchString(lines[i]) &&
				!hrRe.MatchString(lines[i]) && !ulRe.MatchString(lines[i]) && !olRe.MatchString(lines[i]) &&
				!strings.HasPrefix(strings.TrimSpace(lines[i]), ">") && !isTableStart(lines, i) {
				p = append(p, strings.TrimSpace(lines[i]))
				i++
			}
			r.sb.WriteString("<p>" + r.inline(strings.Join(p, " ")) + "</p>\n")
		}
	}
}

// cells splits a table row on pipes that are not inside code spans or escaped.
func cells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") {
		// Keep a trailing pipe if it is escaped with an odd number of backslashes.
		bs := 0
		for j := len(row) - 2; j >= 0 && row[j] == '\\'; j-- {
			bs++
		}
		if bs%2 == 0 {
			row = row[:len(row)-1]
		}
	}
	var out []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(row); i++ {
		c := row[i]
		switch {
		case c == '\\' && i+1 < len(row) && row[i+1] == '|':
			cur.WriteByte('|')
			i++
		case c == '`':
			inCode = !inCode
			cur.WriteByte(c)
		case c == '|' && !inCode:
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(out, strings.TrimSpace(cur.String()))
}
