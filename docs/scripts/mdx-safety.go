//go:build ignore

// mdx-safety checks that docs pages compile as MDX (the Docusaurus 3 build
// parses every .mdx page with @mdx-js/mdx). Outside fenced code blocks and
// inline code spans it flags:
//
//   - a tag-like token (<name>, </name>, <!-- -->, <>, <https://...>) whose
//     name is not in the allow-list of components and HTML elements the docs
//     legitimately use;
//   - any tag that is opened and never closed (or closed by a different
//     name), because MDX has no void-element exception: write <br />;
//   - a < that is not followed by whitespace and is not a valid tag (<=, <-, <3, <<);
//   - an unescaped { or } (a JavaScript expression in MDX).
//
// Front matter, fenced blocks (``` and ~~~, also indented in lists or block
// quotes), multi-backtick code spans, backslash escapes, {/* comments */},
// heading ids ({#id}) and top-level import / export blocks are skipped.
//
// Files in format "detect" mode: only .mdx pages are parsed as MDX; plain .md
// pages are CommonMark and are skipped unless -md is given. Paths excluded by
// website/docusaurus.config.ts (README.md, scripts/, _templates/ ...) are
// skipped as well.
//
// Usage, from the repository root:
//
//	go run docs/scripts/mdx-safety.go -docs=docs/
//	go run docs/scripts/mdx-safety.go -docs=docs/ -list-tags
//
// Test: go test docs/scripts/mdx-safety.go docs/scripts/mdx_safety_test.go
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// allowedTags lists the JSX components and HTML elements the docs may use.
// Every one must be opened and closed (or self-closed) like any other tag.
var allowedTags = map[string]bool{
	// Docusaurus components
	"Tabs": true, "TabItem": true, "Admonition": true, "Details": true,
	// Note is registered in website/src/theme/MDXComponents.tsx
	"Note": true,
	// HTML elements used in prose
	"details": true, "summary": true, "br": true, "a": true, "p": true,
	"div": true, "span": true, "img": true, "sub": true, "sup": true,
	"kbd": true, "code": true, "pre": true, "strong": true, "em": true,
	"b": true, "i": true, "table": true, "thead": true, "tbody": true,
	"tr": true, "th": true, "td": true, "ul": true, "ol": true, "li": true,
	"hr": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"video": true, "source": true, "iframe": true,
	// Custom reference component handled by the link validator
	"reference": true,
}

// excludedPrefixes mirrors docs.exclude in website/docusaurus.config.ts.
var excludedPrefixes = []string{"scripts/", "_templates/", "implementation/"}

var excludedFiles = map[string]bool{
	"README.md": true, "CONTRIBUTING_DOCS.md": true,
	"DOCUMENTATION_STYLE_GUIDE.md": true, "QUALITY_TOOLS_QUICK_REFERENCE.md": true,
}

// Hit is one MDX-unsafe construct.
type Hit struct {
	Line int
	Msg  string
}

var (
	fenceRe     = regexp.MustCompile("^[ \\t>]*(`{3,}|~{3,})(.*)$")
	headingRe   = regexp.MustCompile(`^\s{0,3}#{1,6}\s`)
	tagNameRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*`)
	headingIDRe = regexp.MustCompile(`^\{#[^{}\n]*\}\s*$`)
)

type openTag struct {
	name string
	line int
}

// CheckMDX returns the hits of one document's text. allow may be nil to skip
// the allow-list rule (used by -list-tags).
func CheckMDX(src string, allow map[string]bool, used map[string]bool) []Hit {
	var hits []Hit
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var stack []openTag

	i := 0
	// Front matter.
	if len(lines) > 0 && strings.TrimRight(lines[0], " \t") == "---" {
		for j := 1; j < len(lines); j++ {
			if strings.TrimRight(lines[j], " \t") == "---" {
				i = j + 1
				break
			}
		}
	}

	var block []string
	var blockLines []int
	flush := func() {
		if len(block) == 0 {
			return
		}
		scanBlock(block, blockLines, allow, used, &stack, &hits)
		block, blockLines = nil, nil
	}

	var fenceChar byte
	fenceLen := 0
	inESM := false
	for ; i < len(lines); i++ {
		ln := lines[i]
		if fenceLen > 0 {
			if m := fenceRe.FindStringSubmatch(ln); m != nil && m[1][0] == fenceChar &&
				len(m[1]) >= fenceLen && strings.TrimSpace(m[2]) == "" {
				fenceLen = 0
			}
			continue
		}
		if strings.TrimSpace(ln) == "" {
			flush()
			inESM = false
			continue
		}
		if inESM {
			continue
		}
		if m := fenceRe.FindStringSubmatch(ln); m != nil &&
			!(m[1][0] == '`' && strings.Contains(m[2], "`")) {
			flush()
			fenceChar, fenceLen = m[1][0], len(m[1])
			continue
		}
		if len(block) == 0 && (strings.HasPrefix(ln, "import ") || strings.HasPrefix(ln, "export ")) {
			inESM = true
			continue
		}
		block = append(block, ln)
		blockLines = append(blockLines, i+1)
	}
	flush()
	for _, t := range stack {
		hits = append(hits, Hit{t.line, fmt.Sprintf("tag <%s> is opened and never closed (put it in backticks, or close it)", t.name)})
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].Line < hits[b].Line })
	return hits
}

func scanBlock(block []string, lineNo []int, allow, used map[string]bool, stack *[]openTag, hits *[]Hit) {
	var sb strings.Builder
	var lineOf []int
	for _, l := range block {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	s := sb.String()
	for k, l := range block {
		for j := 0; j < len(l)+1; j++ {
			lineOf = append(lineOf, lineNo[k])
		}
	}
	lineOf = append(lineOf, lineNo[len(lineNo)-1])

	hit := func(pos int, msg string) { *hits = append(*hits, Hit{lineOf[pos], msg}) }

	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '\\':
			i += 2
		case '`':
			n := 1
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			end := -1
			for j := i + n; j < len(s); {
				if s[j] != '`' {
					j++
					continue
				}
				m := 1
				for j+m < len(s) && s[j+m] == '`' {
					m++
				}
				if m == n {
					end = j + m
					break
				}
				j += m
			}
			if end < 0 {
				i += n
			} else {
				i = end
			}
		case '{':
			rest := s[i:]
			if strings.HasPrefix(rest, "{/*") {
				if e := strings.Index(rest, "*/}"); e >= 0 {
					i += e + 3
					continue
				}
			}
			if isHeadingLine(s, i) {
				if e := strings.IndexByte(rest, '\n'); e >= 0 {
					rest = rest[:e]
				}
				if headingIDRe.MatchString(rest) {
					i += len(rest)
					continue
				}
			}
			hit(i, "unescaped { starts a JavaScript expression (use `{...}` in backticks or \\{)")
			i++
		case '}':
			hit(i, "unescaped } (use `}` in backticks or \\})")
			i++
		case '<':
			i = scanTag(s, i, hit, allow, used, stack, lineOf)
		default:
			i++
		}
	}
}

func isHeadingLine(s string, pos int) bool {
	st := strings.LastIndexByte(s[:pos], '\n') + 1
	return headingRe.MatchString(s[st:])
}

// scanTag handles a '<' at s[i] and returns the index to continue from.
func scanTag(s string, i int, hit func(int, string), allow, used map[string]bool, stack *[]openTag, lineOf []int) int {
	if i+1 >= len(s) {
		return i + 1
	}
	next := s[i+1]
	switch {
	case next == '!' || next == '?' || next == '>':
		if strings.HasPrefix(s[i:], "<!--") {
			hit(i, "HTML comment is not valid MDX (use {/* ... */} or remove it)")
			if e := strings.Index(s[i:], "-->"); e >= 0 {
				return i + e + 3
			}
			return i + 4
		}
		hit(i, "`<"+string(next)+"` is not valid MDX (escape as \\< or &lt;, or use backticks)")
		return i + 2
	case next == '/':
		m := tagNameRe.FindString(s[i+2:])
		if m == "" {
			hit(i, "`</` without a tag name (escape as \\< or &lt;, or use backticks)")
			return i + 2
		}
		j := i + 2 + len(m)
		for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
			j++
		}
		if j >= len(s) || s[j] != '>' {
			hit(i, fmt.Sprintf("malformed closing tag </%s", m))
			return i + 2
		}
		if used != nil {
			used[m] = true
		}
		if allow != nil && !allow[m] {
			hit(i, fmt.Sprintf("tag </%s> is not in the allow-list (put it in backticks)", m))
		}
		popTag(stack, m, func(msg string) { hit(i, msg) })
		return j + 1
	case (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z'):
		name := tagNameRe.FindString(s[i+1:])
		j := i + 1 + len(name)
		selfClose := false
		closed := false
	attrs:
		for j < len(s) {
			switch s[j] {
			case '"', '\'':
				q := s[j]
				k := strings.IndexByte(s[j+1:], q)
				if k < 0 {
					break attrs
				}
				j += k + 2
			case '{':
				depth := 0
				for j < len(s) {
					if s[j] == '{' {
						depth++
					} else if s[j] == '}' {
						depth--
						if depth == 0 {
							j++
							break
						}
					}
					j++
				}
			case '/':
				if j+1 < len(s) && s[j+1] == '>' {
					selfClose, closed = true, true
					j += 2
					break attrs
				}
				j++
			case '>':
				closed = true
				j++
				break attrs
			default:
				j++
			}
		}
		if !closed {
			hit(i, fmt.Sprintf("tag <%s ...> is never terminated with > (put it in backticks, or escape as \\<)", name))
			return i + 1 + len(name)
		}
		if used != nil {
			used[name] = true
		}
		if allow != nil && !allow[name] {
			hit(i, fmt.Sprintf("tag <%s> is not in the allow-list (put it in backticks, or escape as \\<)", name))
			return j
		}
		if !selfClose {
			*stack = append(*stack, openTag{name, lineOf[i]})
		}
		return j
	}
	if next == ' ' || next == '\t' || next == '\n' {
		return i + 1
	}
	hit(i, "`<"+string(next)+"` is not valid MDX: a < not followed by whitespace starts a tag (put the comparison in backticks, or use &lt;)")
	return i + 1
}

func popTag(stack *[]openTag, name string, report func(string)) {
	st := *stack
	for k := len(st) - 1; k >= 0; k-- {
		if st[k].name == name {
			if k != len(st)-1 {
				report(fmt.Sprintf("closing </%s> crosses unclosed <%s> opened at line %d", name, st[len(st)-1].name, st[len(st)-1].line))
			}
			*stack = st[:k]
			return
		}
	}
	report(fmt.Sprintf("closing </%s> has no matching opening tag", name))
}

func excluded(rel string) bool {
	if excludedFiles[rel] {
		return true
	}
	for _, p := range excludedPrefixes {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

func main() {
	docs := flag.String("docs", "docs/", "documentation root")
	md := flag.Bool("md", false, "also check .md pages (CommonMark in Docusaurus detect mode, so off by default)")
	list := flag.Bool("list-tags", false, "print every tag name found (skips the allow-list rule) and exit")
	flag.Parse()

	var files []string
	err := filepath.Walk(*docs, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(*docs, p)
		rel = filepath.ToSlash(rel)
		ext := filepath.Ext(p)
		if (ext == ".mdx" || (*md && ext == ".md")) && !excluded(rel) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	sort.Strings(files)

	used := map[string]bool{}
	total, bad := 0, 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		allow := allowedTags
		if *list {
			allow = nil
		}
		hits := CheckMDX(string(b), allow, used)
		if len(hits) > 0 {
			bad++
		}
		for _, h := range hits {
			total++
			if !*list {
				fmt.Printf("%s:%d: %s\n", f, h.Line, h.Msg)
			}
		}
	}
	if *list {
		var names []string
		for n := range used {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Println(strings.Join(names, "\n"))
		return
	}
	fmt.Printf("mdx-safety: %d files checked, %d hits in %d files\n", len(files), total, bad)
	if total > 0 {
		os.Exit(1)
	}
}
