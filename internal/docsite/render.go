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
	"strings"
)

var (
	headRe  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	ulRe    = regexp.MustCompile(`^\s{0,3}[-*+]\s+(.*)$`)
	olRe    = regexp.MustCompile(`^\s{0,3}\d+[.)]\s+(.*)$`)
	hrRe    = regexp.MustCompile(`^\s{0,3}(?:-{3,}|\*{3,}|_{3,})\s*$`)
	tblSep  = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	linkRe  = regexp.MustCompile(`(!?)\[([^\]]*)\]\(([^)\s]*)(?:\s+"[^"]*")?\)`)
	codeRe  = regexp.MustCompile("`([^`]+)`")
	boldRe  = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	emRe    = regexp.MustCompile(`(^|[^*\w])\*([^*\s][^*]*)\*([^*\w]|$)`)
	fenceRe = regexp.MustCompile("^\\s{0,3}(```+|~~~+)\\s*(\\S*)")
)

// Slug is the anchor GitHub gives a heading: lower case, punctuation dropped, spaces to hyphens.
func Slug(heading string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(StripInline(heading)) {
		switch {
		case r == ' ' || r == '-':
			sb.WriteRune('-')
		case r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127 && isLetter(r):
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func isLetter(r rune) bool { return strings.ToLower(string(r)) != strings.ToUpper(string(r)) }

// StripInline removes the inline markup from a heading's text, leaving what is shown.
func StripInline(s string) string {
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
	// Protect code spans, then escape, then apply the rest.
	var codes []string
	s = codeRe.ReplaceAllStringFunc(s, func(m string) string {
		codes = append(codes, "<code>"+html.EscapeString(m[1:len(m)-1])+"</code>")
		return "\x00" + string(rune('A'+len(codes)-1)) + "\x00"
	})
	var out strings.Builder
	last := 0
	for _, loc := range linkRe.FindAllStringSubmatchIndex(s, -1) {
		out.WriteString(r.emph(html.EscapeString(s[last:loc[0]])))
		bang, text, target := s[loc[2]:loc[3]], s[loc[4]:loc[5]], s[loc[6]:loc[7]]
		if r.mapLink != nil {
			target = r.mapLink(target)
		}
		if bang == "!" {
			out.WriteString(`<img src="` + html.EscapeString(safeURL(target)) + `" alt="` + html.EscapeString(text) + `">`)
		} else {
			out.WriteString(`<a href="` + html.EscapeString(safeURL(target)) + `">` + r.emph(html.EscapeString(text)) + `</a>`)
		}
		last = loc[1]
	}
	out.WriteString(r.emph(html.EscapeString(s[last:])))
	res := out.String()
	for i, c := range codes {
		res = strings.ReplaceAll(res, "\x00"+string(rune('A'+i))+"\x00", c)
	}
	return res
}

// safeURL keeps javascript: and other script-bearing schemes out of links.
func safeURL(u string) string {
	l := strings.ToLower(strings.TrimSpace(u))
	for _, bad := range []string{"javascript:", "data:", "vbscript:"} {
		if strings.HasPrefix(l, bad) {
			return "#"
		}
	}
	return u
}

func (r *renderer) emph(s string) string {
	s = boldRe.ReplaceAllString(s, "<strong>$1</strong>")
	return emRe.ReplaceAllString(s, "$1<em>$2</em>$3")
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
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
				code = append(code, lines[i])
				i++
			}
			i++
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
				id = slug + "-" + itoa(n)
			}
			r.seen[slug]++
			lv := itoa(len(m[1]))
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
		case strings.Contains(l, "|") && i+1 < len(lines) && tblSep.MatchString(lines[i+1]):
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
				!ulRe.MatchString(lines[i]) && !olRe.MatchString(lines[i]) && !strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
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
	row = strings.TrimSuffix(row, "|")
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

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
