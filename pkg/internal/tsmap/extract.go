package tsmap

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
)

// Case is one test case of a TS test file: an it / test call, with the chain
// of describe titles around it. An .each case is one Case (the template
// title), with the literal table size when the table is a literal.
type Case struct {
	Path  string   // repo-relative path of the test file
	Chain []string // describe titles, outermost first
	Title string   // the it / test title (template title for .each)
	Line  int      // line of the it / test call
	Kind  string   // "it" or "test"
	// Flags: any of skip, todo, only, each, dynamic, fails, concurrent, runIf, skipIf.
	// "dynamic" marks a title that is not a plain literal or a .each table
	// that is not a literal array / tagged template.
	Flags []string
	Each  int // literal table size of an .each case, 0 when unknown or not .each
}

// HasFlag reports whether the case carries the flag.
func (c Case) HasFlag(f string) bool {
	for _, x := range c.Flags {
		if x == f {
			return true
		}
	}
	return false
}

// ChainTitle is the describe chain and the title joined with " > ".
func (c Case) ChainTitle() string {
	return strings.Join(append(append([]string{}, c.Chain...), c.Title), " > ")
}

// Key returns the stable key of a case: a hash of the path and the title
// chain. occ is the 1-based occurrence number among cases of the file with the
// same chain and title (1 for the first); it is part of the hash only above 1.
func Key(path, chainTitle string, occ int) string {
	h := sha1.New()
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write([]byte(chainTitle))
	if occ > 1 {
		_, _ = fmt.Fprintf(h, "\x00#%d", occ)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

type tokKind int

const (
	tIdent tokKind = iota
	tStr
	tTmpl
	tNum
	tPunct
	tRegex
)

type token struct {
	kind       tokKind
	text       string // ident name, punct char, string value, template raw text
	start, end int    // byte offsets in the source
	line       int
}

type lexer struct {
	src  string
	pos  int
	line int
	toks []token
}

var regexAfterKeyword = map[string]bool{
	"return": true, "typeof": true, "case": true, "in": true, "of": true, "delete": true,
	"void": true, "throw": true, "new": true, "else": true, "do": true, "instanceof": true,
	"yield": true, "await": true,
}

// regexAfterPunct lists the punctuation after which a '/' starts a regex
// literal: operators and opening brackets, never a closing one.
var regexAfterPunct = map[string]bool{
	"(": true, ",": true, "=": true, ":": true, "[": true, "!": true, "&": true, "|": true, "?": true,
	"{": true, ";": true, "+": true, "-": true, "*": true, "%": true, "<": true, ">": true, "~": true, "^": true,
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}
func isIdentPart(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// regexAllowed reports whether a '/' at the current position starts a regex
// literal, judged by the previous significant token.
func (l *lexer) regexAllowed() bool {
	if len(l.toks) == 0 {
		return true
	}
	p := l.toks[len(l.toks)-1]
	switch p.kind {
	case tIdent:
		return regexAfterKeyword[p.text]
	case tPunct:
		// a regex may follow an operator or an opening bracket, never a closing one
		return regexAfterPunct[p.text]
	default:
		return false
	}
}

func (l *lexer) emit(k tokKind, text string, start, startLine int) {
	l.toks = append(l.toks, token{kind: k, text: text, start: start, end: l.pos, line: startLine})
}

// lexAll tokenises the whole source.
func lexAll(src string) []token {
	l := &lexer{src: src, line: 1}
	l.run(false)
	return l.toks
}

// run lexes until the end of the source or, when inTemplate is set, until the
// unmatched '}' that closes a ${ ... } substitution (which it consumes).
func (l *lexer) run(inTemplate bool) {
	depth := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r':
			l.pos++
		case c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '/':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
		case c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '*':
			l.pos += 2
			for l.pos < len(l.src) && (l.src[l.pos] != '*' || l.pos+1 >= len(l.src) || l.src[l.pos+1] != '/') {
				if l.src[l.pos] == '\n' {
					l.line++
				}
				l.pos++
			}
			l.pos += 2
		case c == '/' && l.regexAllowed():
			l.lexRegex()
		case c == '"' || c == '\'':
			l.lexString(c)
		case c == '`':
			l.lexTemplate()
		case c >= '0' && c <= '9':
			s := l.pos
			for l.pos < len(l.src) && (isIdentPart(l.src[l.pos]) || l.src[l.pos] == '.') {
				l.pos++
			}
			l.emit(tNum, l.src[s:l.pos], s, l.line)
		case isIdentStart(c):
			s := l.pos
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			l.emit(tIdent, l.src[s:l.pos], s, l.line)
		default:
			if inTemplate {
				switch c {
				case '{':
					depth++
				case '}':
					if depth == 0 {
						l.pos++
						return
					}
					depth--
				}
			}
			s := l.pos
			l.pos++
			l.emit(tPunct, string(c), s, l.line)
		}
	}
}

func (l *lexer) lexRegex() {
	s, line := l.pos, l.line
	l.pos++
	inClass := false
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\n' { // not a regex after all: bail out as a division
			l.pos = s + 1
			l.emit(tPunct, "/", s, line)
			return
		}
		if c == '\\' {
			l.pos += 2
			continue
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		} else if c == '/' && !inClass {
			l.pos++
			break
		}
		l.pos++
	}
	for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
		l.pos++
	}
	l.emit(tRegex, l.src[s:l.pos], s, line)
}

func (l *lexer) lexString(q byte) {
	s, line := l.pos, l.line
	l.pos++
	var b strings.Builder
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == q {
			l.pos++
			break
		}
		if c == '\n' { // unterminated: stop
			break
		}
		if c == '\\' && l.pos+1 < len(l.src) {
			n := l.src[l.pos+1]
			switch n {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '\n':
				l.line++
			default:
				b.WriteByte(n)
			}
			l.pos += 2
			continue
		}
		b.WriteByte(c)
		l.pos++
	}
	l.emit(tStr, b.String(), s, line)
}

// lexTemplate consumes a template literal. The token text is the raw text
// between the backticks with every ${...} substitution kept verbatim.
func (l *lexer) lexTemplate() {
	s, line := l.pos, l.line
	l.pos++
	var b strings.Builder
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '`':
			l.pos++
			l.emit(tTmpl, b.String(), s, line)
			return
		case c == '\\' && l.pos+1 < len(l.src):
			n := l.src[l.pos+1]
			switch n {
			case '\n':
				l.line++
			case '`', '$', '\\':
				b.WriteByte(n)
			default:
				b.WriteByte(c)
				b.WriteByte(n)
			}
			l.pos += 2
		case c == '$' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '{':
			st := l.pos
			l.pos += 2
			sub := &lexer{src: l.src, pos: l.pos, line: l.line}
			sub.run(true)
			l.pos, l.line = sub.pos, sub.line
			b.WriteString(l.src[st:l.pos])
		default:
			if c == '\n' {
				l.line++
			}
			b.WriteByte(c)
			l.pos++
		}
	}
	l.emit(tTmpl, b.String(), s, line)
}

// ---- scanner ----

var suiteNames = map[string]bool{"describe": true, "suite": true}
var caseNames = map[string]bool{"it": true, "test": true}

type scope struct {
	title string
	end   int // token index of the closing brace of the describe callback
}

// matchClose returns the index of the token that closes the bracket at i.
func matchClose(toks []token, i int) int {
	open := toks[i].text
	var cl string
	switch open {
	case "(":
		cl = ")"
	case "[":
		cl = "]"
	case "{":
		cl = "}"
	default:
		return -1
	}
	d := 0
	for j := i; j < len(toks); j++ {
		if toks[j].kind != tPunct {
			continue
		}
		switch toks[j].text {
		case "(", "[", "{":
			d++
		case ")", "]", "}":
			d--
			if d == 0 {
				if toks[j].text == cl {
					return j
				}
				return -1
			}
		}
	}
	return -1
}

func isP(t token, s string) bool { return t.kind == tPunct && t.text == s }

// call is a parsed describe / it / test call head.
type call struct {
	name      string
	flags     []string
	each      bool
	tableSize int
	argsOpen  int // index of '(' of the title call
	argsClose int
	next      int // index just after the call head's final '('
}

// parseHead parses `name(.mod | .mod(...) | .each`...`)* (`; ok false when the
// tokens are not a test call.
func parseHead(toks []token, i int) (call, bool) {
	c := call{name: toks[i].text}
	j := i + 1
	for j < len(toks) {
		if isP(toks[j], ".") && j+1 < len(toks) && toks[j+1].kind == tIdent {
			mod := toks[j+1].text
			j += 2
			switch mod {
			case "each", "for":
				c.each = true
				c.flags = append(c.flags, "each")
				j = skipTypeArgs(toks, j)
				if j < len(toks) && isP(toks[j], "(") {
					cl := matchClose(toks, j)
					if cl < 0 {
						return c, false
					}
					c.tableSize = literalTable(toks, j, cl)
					j = cl + 1
				} else if j < len(toks) && toks[j].kind == tTmpl {
					c.tableSize = taggedTableSize(toks[j].text)
					j++
				} else {
					return c, false
				}
			case "skipIf", "runIf":
				c.flags = append(c.flags, mod)
				if j < len(toks) && isP(toks[j], "(") {
					cl := matchClose(toks, j)
					if cl < 0 {
						return c, false
					}
					j = cl + 1
				}
			case "skip", "todo", "only", "fails", "concurrent":
				c.flags = append(c.flags, mod)
			case "sequential", "shuffle":
			default: // extend, configure, ... : not a case
				return c, false
			}
			continue
		}
		break
	}
	j = skipTypeArgs(toks, j)
	if j >= len(toks) || !isP(toks[j], "(") {
		return c, false
	}
	cl := matchClose(toks, j)
	if cl < 0 {
		return c, false
	}
	c.argsOpen, c.argsClose, c.next = j, cl, j+1
	return c, true
}

// skipTypeArgs skips a TS generic argument list `<...>` at j, if any.
func skipTypeArgs(toks []token, j int) int {
	if j >= len(toks) || !isP(toks[j], "<") {
		return j
	}
	d := 0
	for k := j; k < len(toks) && k < j+80; k++ {
		if isP(toks[k], "<") {
			d++
		} else if isP(toks[k], ">") {
			d--
			if d == 0 {
				return k + 1
			}
		} else if isP(toks[k], ";") || isP(toks[k], "{") && false {
			break
		}
	}
	return j
}

// literalTable returns the number of rows of a literal array table argument
// `( [a, b, c] )`, or 0 when it is not a plain literal array.
func literalTable(toks []token, open, cl int) int {
	if open+1 >= cl || !isP(toks[open+1], "[") {
		return 0
	}
	ac := matchClose(toks, open+1)
	if ac > 0 && ac+1 < cl && toks[ac+1].kind == tIdent && toks[ac+1].text == "as" {
		cl = ac + 1 // `[...] as const`: a type assertion on the literal
	}
	if ac < 0 || ac+1 != cl {
		// `[..].map(...)`, `[..].flatMap` and the like are not literal.
		return 0
	}
	if ac == open+2 {
		return 0
	}
	n, d, last := 1, 0, token{}
	for j := open + 2; j < ac; j++ {
		t := toks[j]
		if t.kind == tPunct {
			switch t.text {
			case "(", "[", "{":
				d++
			case ")", "]", "}":
				d--
			case ",":
				if d == 0 {
					n++
				}
			}
		}
		if d == 0 && isP(t, ".") && j+2 < ac && isP(toks[j+1], ".") && isP(toks[j+2], ".") {
			return 0 // spread: dynamic
		}
		last = t
	}
	if isP(last, ",") {
		n--
	}
	return n
}

// taggedTableSize counts the rows of a tagged-template table: the non-empty
// lines after the header line.
func taggedTableSize(raw string) int {
	n := 0
	for _, ln := range strings.Split(raw, "\n") {
		if strings.TrimSpace(ln) != "" {
			n++
		}
	}
	if n > 0 {
		n--
	}
	return n
}

// titleOf evaluates the first argument of the call: string / template
// literals joined with +. dynamic is true when any part is not a literal or a
// template carries ${...} substitutions in a non-.each call.
func titleOf(src string, toks []token, c call) (title string, dynamic bool, calleeFrom int) {
	var b strings.Builder
	j := c.argsOpen + 1
	lit := true
	expectOperand := true
	d := 0
	start := j
	for ; j < c.argsClose; j++ {
		t := toks[j]
		if d == 0 && isP(t, ",") {
			break
		}
		if t.kind == tPunct {
			switch t.text {
			case "(", "[", "{":
				d++
			case ")", "]", "}":
				d--
			}
		}
		switch {
		case d == 0 && expectOperand && (t.kind == tStr || t.kind == tTmpl):
			b.WriteString(t.text)
			expectOperand = false
		case d == 0 && !expectOperand && isP(t, "+"):
			expectOperand = true
		default:
			lit = false
		}
	}
	if !lit || expectOperand || j == start {
		// not a literal: use the source text of the argument
		if j > start {
			return strings.Join(strings.Fields(src[toks[start].start:toks[j-1].end]), " "), true, j
		}
		return "", true, j
	}
	return b.String(), false, j
}

// ExtractFile returns the cases of one TS test file, in source order.
func ExtractFile(path, src string) []Case {
	toks := lexAll(src)
	var cases []Case
	var stack []scope
	for i := 0; i < len(toks); i++ {
		for len(stack) > 0 && i > stack[len(stack)-1].end {
			stack = stack[:len(stack)-1]
		}
		t := toks[i]
		if t.kind != tIdent || (!suiteNames[t.text] && !caseNames[t.text]) {
			continue
		}
		if i > 0 && isP(toks[i-1], ".") {
			continue
		}
		c, ok := parseHead(toks, i)
		if !ok {
			continue
		}
		title, dyn, _ := titleOf(src, toks, c)
		flags := append([]string{}, c.flags...)
		if dyn {
			flags = append(flags, "dynamic")
		} else if !c.each && strings.Contains(title, "${") {
			flags = append(flags, "dynamic")
		}
		if c.each && c.tableSize == 0 {
			flags = append(flags, "dynamic")
		}
		if suiteNames[t.text] {
			// find the callback body: a '{' preceded by '>' (arrow) or ')'
			bodyOpen := -1
			d := 0
			for j := c.argsOpen + 1; j < c.argsClose; j++ {
				tj := toks[j]
				if tj.kind != tPunct {
					continue
				}
				switch tj.text {
				case "(", "[":
					d++
				case ")", "]":
					d--
				case "{":
					if d == 0 && j > 0 && (isP(toks[j-1], ">") || isP(toks[j-1], ")")) {
						bodyOpen = j
					}
					if bodyOpen < 0 {
						cl := matchClose(toks, j)
						if cl > 0 {
							j = cl
						}
					}
				}
				if bodyOpen >= 0 {
					break
				}
			}
			if bodyOpen >= 0 {
				if end := matchClose(toks, bodyOpen); end > 0 {
					stack = append(stack, scope{title: title, end: end})
					i = bodyOpen
					continue
				}
			}
			i = c.argsClose
			continue
		}
		chain := make([]string, len(stack))
		for k, s := range stack {
			chain[k] = s.title
		}
		cases = append(cases, Case{
			Path: path, Chain: chain, Title: title, Line: t.line, Kind: t.text,
			Flags: flags, Each: c.tableSize,
		})
		i = c.argsClose
	}
	return cases
}

// UniqueKeys assigns keys to the cases of one file and returns the chain-title
// text of each (with " #n" appended to repeated ones, n >= 2).
func UniqueKeys(cases []Case) (keys, chainTitles []string) {
	seen := map[string]int{}
	for _, c := range cases {
		ct := c.ChainTitle()
		seen[ct]++
		n := seen[ct]
		if n > 1 {
			ct = fmt.Sprintf("%s #%d", ct, n)
		}
		keys = append(keys, Key(c.Path, c.ChainTitle(), n))
		chainTitles = append(chainTitles, ct)
	}
	return keys, chainTitles
}
