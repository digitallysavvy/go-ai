package codemode

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// stripTypeScriptAnnotations removes type-only TypeScript syntax from
// code-mode source so it can run as plain JavaScript in QuickJS.
//
// This mirrors what TypeScript code-mode actually does before execution.
// The `code-mode` package delegates execution to the `run` package
// (https://www.npmjs.com/package/run), whose
// dist/utils/source-cache.js#stripSnippetTypes wraps the raw snippet as
// `async function __runUser__(){ <snippet> }` and calls Node's built-in
// `node:module` `stripTypeScriptTypes(source)` (Node's "type stripping"
// feature, https://nodejs.org/api/typescript.html, backed by the Amaro/swc
// TypeScript parser) in its default "strip" mode, then slices the wrapper
// back off. That function erases type-only syntax in place -- replacing it
// with the equivalent amount of whitespace so line/column numbers in stack
// traces are preserved -- and throws:
//   - ERR_INVALID_TYPESCRIPT_SYNTAX for a genuine parse error (including
//     `import`/`export`, which cannot appear inside the function-body
//     wrapper regardless of TypeScript syntax), or
//   - ERR_UNSUPPORTED_TYPESCRIPT_SYNTAX for TypeScript syntax that is
//     erasable in principle but not supported by Node's "strip-only" mode
//     without full transformation: enums, namespaces/modules with a body,
//     and constructor parameter properties.
//
// Critically, `stripSnippetTypes` catches *any* error from
// `stripTypeScriptTypes` and falls back to returning the snippet
// unmodified: `catch { return source; }`. So in practice a snippet
// containing unsupported syntax is never rejected by the stripper itself --
// it is handed to the JavaScript engine unstripped, where the leftover
// TypeScript-only syntax (an invalid token as far as the engine is
// concerned) fails with a normal JavaScript SyntaxError instead of a
// TypeScript-specific message.
//
// This Go port matches that fallback exactly: on any error (enums,
// namespaces/modules with a body, constructor parameter properties, or
// anything else this scanner cannot confidently strip -- an unbalanced
// construct, or TypeScript syntax outside the set below), it returns the
// original source unmodified alongside the error, and its one caller
// (RunCodeMode) discards the error and runs that unmodified source, letting
// QuickJS report an ordinary syntax error if it truly isn't valid
// JavaScript -- never a stripper-specific rejection.
//
// Supported erasable syntax (verified against Node's stripTypeScriptTypes
// directly -- see the package's strip_types_test.go for the exact cases):
//   - Type annotations on `const`/`let`/`var` declarators (including
//     multiple comma-separated declarators), function/method parameters
//     (including default values, destructuring, and rest parameters), and
//     function/method/arrow return types.
//   - `as` and `satisfies` type assertions, including chained
//     (`x as A as B`) and `as const`.
//   - Type parameters/arguments on function and class declarations
//     (including a default, `<T = number>`), a bare generic arrow function
//     expression (`<T,>(x: T) => x`, `<T>(x: T): T => x` -- no trailing
//     comma is required, since code-mode snippets are always parsed as
//     `.ts`, which has no JSX to disambiguate from), and call/`new`
//     expressions (`f<T>()`, `new Box<T>()`), disambiguated from `<`/`>`
//     comparisons.
//   - `interface Name { ... }` and `type Name = ...;` declarations
//     (top-level only, not nested inside an expression).
//   - Non-null assertions (`foo!.bar`) and definite assignment assertions
//     (`let x!: number;`, a class field `x!: number;`).
//   - Optional markers on parameters and class fields (`x?: number`).
//   - A function/method's `this` parameter (`function f(this: Window, x:
//     number)`), erased entirely -- name, type, and the comma that followed
//     it -- since `this` can never legally be a JavaScript parameter name.
//   - Function types (`let f: (a: number) => void`), `catch (e: unknown)`,
//     object-literal method signatures, `${x as T}` inside template
//     literals, abstract members and class index signatures.
//
// Type syntax is blanked, not removed: the erased text becomes spaces and
// keeps its line breaks, as Node does, so line and column numbers in errors
// still match the source. A static `import`/`export` (type-only forms
// included) cannot appear in the function body the snippet is wrapped in, so
// Node rejects it and the snippet runs unmodified; so does `<T>expr`.
//   - Class member access modifiers (`public`/`private`/`protected`) and
//     `readonly`/`override`/`declare`, plus bodyless (abstract or overload)
//     member/function signatures, which are erased entirely.
//   - `declare` ambient statements (`declare var/let/const/function/class`,
//     `declare abstract class`), erased entirely.
//
// String, template-literal, regular-expression-literal, and comment
// contents are never inspected for TypeScript syntax.
//
// It never panics: stripping runs on untrusted, model-written source, so a
// panic anywhere in the lexer or transforms is recovered and treated like
// any other strip error -- the source is returned unmodified along with the
// error, and the caller runs it as-is (TS stripSnippetTypes fallback).
func stripTypeScriptAnnotations(src string) (string, error) {
	return stripWithRecover(src, stripTypeScriptAnnotationsUnchecked)
}

// stripWithRecover runs core on src, converting a panic into an error with
// the original source returned unmodified. core is a parameter (rather than
// a package-level hook) so tests can exercise the recover path without
// mutating shared state.
func stripWithRecover(src string, core func(string) (string, error)) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = src
			err = fmt.Errorf("codemode: TypeScript type stripper panicked: %s", cycleguard.PanicText(r))
		}
	}()
	return core(src)
}

// stripTypeScriptAnnotationsUnchecked is the stripper without panic
// recovery. Only stripTypeScriptAnnotations and tests call it directly.
func stripTypeScriptAnnotationsUnchecked(src string) (string, error) {
	tokens := tokenizeTS(src)
	if err := checkBracketBalance(tokens); err != nil {
		return src, err
	}
	kept, err := stripTSTokens(tokens)
	if err != nil {
		return src, err
	}
	return blankDropped(src, kept), nil
}

// maxStripNesting bounds how deeply brackets and template substitutions may
// nest in a snippet the stripper works on. The transforms rescan the enclosing
// span at every level, so nesting costs quadratic time (a 256 KiB snippet of
// nested parentheses took minutes); no real snippet nests anywhere near this
// deep. A deeper one is left unmodified, like any source the stripper rejects.
const maxStripNesting = 256

// templateNestingDepth is the deepest `${` nesting inside a template literal
// token (braces inside nested strings are not told apart; it only bounds work).
func templateNestingDepth(text string) int {
	depth, max := 0, 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '$':
			if i+1 < len(text) && text[i+1] == '{' {
				depth++
				i++
				if depth > max {
					max = depth
				}
			}
		case '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return max
}

// checkBracketBalance rejects a snippet whose ( [ { ) ] } do not pair up, as
// Node's parser does for the wrapped `async function __runUser__(){ ... }`
// (so `x = a as T);` is a syntax error, not something to blank). The wrapper's
// own braces take part: a leading `}` closes the function body and is fine as
// long as a later `{` reopens one for the wrapper's trailing `}`.
func checkBracketBalance(tokens []tsToken) error {
	stack := []string{"{"}
	for _, t := range tokens {
		if t.kind == "string" && strings.HasPrefix(t.text, "`") && templateNestingDepth(t.text) > maxStripNesting {
			return fmt.Errorf("codemode: template literals nested deeper than %d in TypeScript source", maxStripNesting)
		}
		if t.kind != "punct" {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			stack = append(stack, t.text)
			if len(stack) > maxStripNesting+1 {
				return fmt.Errorf("codemode: brackets nested deeper than %d in TypeScript source", maxStripNesting)
			}
		case ")", "]", "}":
			want := map[string]string{")": "(", "]": "[", "}": "{"}[t.text]
			if n := len(stack); n == 0 || stack[n-1] != want {
				return fmt.Errorf("codemode: unbalanced %q in TypeScript source", t.text)
			}
			stack = stack[:len(stack)-1]
		}
	}
	// The wrapper's trailing `}` must close the innermost open bracket, which
	// must therefore be a `{` and the only one left. An empty stack means the
	// snippet closed the wrapper's own brace (a lone `}`) and nothing reopened
	// it, so the wrapper's `}` is the unmatched one.
	switch {
	case len(stack) == 0:
		return fmt.Errorf("codemode: unbalanced %q in TypeScript source", "}")
	case len(stack) != 1 || stack[0] != "{":
		return fmt.Errorf("codemode: unbalanced %q in TypeScript source", stack[len(stack)-1])
	}
	return nil
}

// blankDropped writes the kept tokens and replaces every dropped span of src
// with spaces, keeping line breaks, like Node's stripTypeScriptTypes: the
// erased type syntax keeps its width, so line and column numbers in errors
// and stack traces still point at the source the model wrote.
func blankDropped(src string, kept []tsToken) string {
	runes := []rune(src)
	var b strings.Builder
	end := 0
	blank := func(from, to int) {
		for _, r := range runes[from:to] {
			// Only visible characters become spaces; whitespace (tabs
			// included) and line breaks stay, like Node.
			switch {
			case unicode.IsSpace(r) || r == 0xFEFF:
				b.WriteRune(r)
			case r < 0x80:
				b.WriteByte(' ')
			case r < 0x800:
				// Node keeps the UTF-8 length of every erased character: a
				// two-byte character becomes a no-break space, a three-byte
				// one an en space, a four-byte one a space and a BOM.
				b.WriteRune(0x00A0)
			case r < 0x10000:
				b.WriteRune(0x2002)
			default:
				b.WriteByte(' ')
				b.WriteRune(0xFEFF)
			}
		}
	}
	for _, t := range kept {
		if t.pos > end && t.pos <= len(runes) {
			blank(end, t.pos)
		}
		b.WriteString(t.text)
		if e := t.pos + len([]rune(t.text)); e > end {
			end = e
		}
	}
	if end < len(runes) {
		blank(end, len(runes))
	}
	return b.String()
}

// tsToken is one lexical token of (possibly-TypeScript) source.
type tsToken struct {
	kind string // "ident", "number", "string", "regex", "punct", "space", "comment"
	text string
	// pos is the rune offset of the token in the source, so the output can
	// blank what was dropped instead of closing the gap.
	pos int
}

// tokenizeTS splits src into tokens, correctly skipping over the contents
// of strings, template literals (including nested `${...}` interpolations,
// which may themselves contain strings/templates), regular expression
// literals, and line/block comments so TypeScript-syntax detection never
// looks inside them.
func tokenizeTS(src string) []tsToken {
	return tokenizeTSWithMemo(src, &regexFailMemo{})
}

// tokenizeTSWithMemo is tokenizeTS with the scan state given by the caller: a
// memo with a nesting limit (see regexFailMemo.limitTemplateDepth) lets the
// caller bound the template nesting the scan follows and ask afterwards
// whether it was exceeded.
func tokenizeTSWithMemo(src string, regexMemo *regexFailMemo) []tsToken {
	runes := []rune(src)
	n := len(runes)
	// Token texts are substrings of src (no allocation per token) when src is
	// valid UTF-8, where the runes re-encode to the same bytes; for invalid
	// UTF-8 (each bad byte decodes to U+FFFD, three bytes) they are built from
	// the runes as before. The slice is sized for a typical token density so
	// appending does not double-and-copy it (round 117 harness: 270 bytes
	// allocated per input byte, mostly per-token strings and slice growth).
	validUTF8 := utf8.ValidString(src)
	curRune, curByte := 0, 0
	text := func(from, to int) string {
		if !validUTF8 {
			return string(runes[from:to])
		}
		if from < curRune { // never taken: the scan only moves forward
			curRune, curByte = 0, 0
		}
		for curRune < from {
			curByte += utf8.RuneLen(runes[curRune])
			curRune++
		}
		start := curByte
		for curRune < to {
			curByte += utf8.RuneLen(runes[curRune])
			curRune++
		}
		return src[start:curByte]
	}
	tokens := make([]tsToken, 0, n/2+16)
	// prevSignificant is the kind/text of the last non-space/non-comment
	// token, used to disambiguate a leading `/` as a regex literal (as
	// opposed to division) the same way real JS lexers do.
	var prevSignificant *tsToken
	// divisionAfterPrev is set when prevSignificant is a `}` closing an
	// expression (object literal) or a `>` closing type arguments: a `/`
	// after either divides instead of starting a regex literal.
	divisionAfterPrev := false
	var braceIsExpr []bool
	i := 0
	for i < n {
		c := runes[i]
		switch {
		case c == '/' && i+1 < n && runes[i+1] == '/':
			j := i + 2
			for j < n && !isLineTerminator(runes[j]) {
				j++
			}
			tokens = append(tokens, tsToken{"comment", text(i, j), i})
			i = j

		case c == '/' && i+1 < n && runes[i+1] == '*':
			j := i + 2
			for j+1 < n && (runes[j] != '*' || runes[j+1] != '/') {
				j++
			}
			end := j + 2
			if end > n {
				end = n
			}
			tokens = append(tokens, tsToken{"comment", text(i, end), i})
			i = end

		case c == '/' && regexAllowedAfter(prevSignificant) && !divisionAfterPrev && !postfixIncDecBefore(tokens, i):
			if end, ok := scanRegexLiteral(runes, i, regexMemo); ok {
				tokens = append(tokens, tsToken{"regex", text(i, end), i})
				i = end
				prevSignificant = &tokens[len(tokens)-1]
				continue
			}
			fallthrough

		case c == '"' || c == '\'':
			j := scanStringLiteral(runes, i)
			tokens = append(tokens, tsToken{"string", text(i, j), i})
			i = j

		case c == '`':
			j := scanTemplateLiteral(runes, i, regexMemo)
			tokens = append(tokens, tsToken{"string", text(i, j), i})
			i = j

		case isDigit(c) || (c == '.' && i+1 < n && isDigit(runes[i+1])):
			j := scanNumber(runes, i)
			tokens = append(tokens, tsToken{"number", text(i, j), i})
			i = j

		case isTSIdentStart(c):
			j := i + 1
			for j < n && isTSIdentPart(runes[j]) {
				j++
			}
			tokens = append(tokens, tsToken{"ident", text(i, j), i})
			i = j

		case isTSWhitespace(c):
			j := i
			for j < n && isTSWhitespace(runes[j]) {
				j++
			}
			tokens = append(tokens, tsToken{"space", text(i, j), i})
			i = j

		default:
			matched := matchTSOperator(runes[i:])
			if matched != "" {
				tokens = append(tokens, tsToken{"punct", matched, i})
				i += len([]rune(matched))
			} else {
				tokens = append(tokens, tsToken{"punct", text(i, i+1), i})
				i++
			}
		}

		if len(tokens) > 0 {
			last := tokens[len(tokens)-1]
			if last.kind != "space" && last.kind != "comment" {
				divisionAfterPrev = false
				if last.kind == "punct" {
					switch last.text {
					case "{":
						braceIsExpr = append(braceIsExpr, braceOpensExpression(prevSignificant))
					case "}":
						if n := len(braceIsExpr); n > 0 {
							divisionAfterPrev = braceIsExpr[n-1]
							braceIsExpr = braceIsExpr[:n-1]
						}
					case ">":
						divisionAfterPrev = closesTypeArguments(tokens)
					}
				}
				prevSignificant = &tokens[len(tokens)-1]
			}
		}
	}
	return tokens
}

// scanStringLiteral scans a single- or double-quoted string starting at
// runes[i] and returns the index just past its closing quote (or past the
// end of input, for an unterminated string).
func scanStringLiteral(runes []rune, i int) int {
	n := len(runes)
	quote := runes[i]
	j := i + 1
	for j < n && runes[j] != quote {
		if runes[j] == '\\' && j+1 < n {
			j += 2
			continue
		}
		j++
	}
	if j < n {
		j++
	}
	return j
}

// scanTemplateLiteral scans a template literal starting at runes[i] == '`'
// and returns the index just past its closing backtick. Interpolations
// (`${...}`) are scanned with scanBalancedExpr, which is itself aware of
// nested strings, template literals, and comments, so a `}`, backtick, or
// quote inside a nested string/template cannot prematurely close the
// interpolation or the outer template.
func scanTemplateLiteral(runes []rune, i int, memo *regexFailMemo) int {
	if memo.limitTemplateDepth {
		// A caller-bounded scan: a template nested deeper than the limit
		// ends the scan at the end of the input (the caller reads
		// templateDepthExceeded), so a deep nesting is followed no further
		// than the limit.
		memo.templateDepth++
		defer func() { memo.templateDepth-- }()
		if memo.templateDepth > memo.maxTemplateDepth {
			memo.templateDepthExceeded = true
			return len(runes)
		}
	}
	n := len(runes)
	j := i + 1
	for j < n {
		c := runes[j]
		switch {
		case c == '\\' && j+1 < n:
			j += 2
		case c == '`':
			return j + 1
		case c == '$' && j+1 < n && runes[j+1] == '{':
			j = scanBalancedExprMemo(runes, j+2, memo)
		default:
			j++
		}
	}
	return j
}

// scanBalancedExpr scans an interpolation expression's tokens starting just
// after its opening `${`, returning the index just past the matching `}`.
// It tracks nested `(`, `[`, `{` bracket depth and recognizes nested
// strings, template literals, and comments so their contents can't disturb
// that count.
func scanBalancedExpr(runes []rune, j int) int {
	return scanBalancedExprMemo(runes, j, &regexFailMemo{})
}

func scanBalancedExprMemo(runes []rune, j int, memo *regexFailMemo) int {
	n := len(runes)
	depth := 0
	// last is the previous significant rune ('a' after an operand), used to
	// tell a regular expression literal from a division.
	var last rune
	for j < n {
		c := runes[j]
		switch {
		case c == '\'' || c == '"':
			j = scanStringLiteral(runes, j)
			last = 'a'
		case c == '`':
			j = scanTemplateLiteral(runes, j, memo)
			last = 'a'
		case c == '/' && j+1 < n && runes[j+1] == '/':
			for j < n && !isLineTerminator(runes[j]) {
				j++
			}
		case c == '/' && j+1 < n && runes[j+1] == '*':
			j += 2
			for j+1 < n && (runes[j] != '*' || runes[j+1] != '/') {
				j++
			}
			j += 2
			if j > n {
				j = n
			}
		case c == '/' && interpolationRegexAllowed(last):
			// A regular expression literal: its quotes, backticks and
			// brackets are not code.
			if end, ok := scanRegexLiteral(runes, j, memo); ok {
				j = end
				last = 'a'
				continue
			}
			last = c
			j++
		case c == '{' || c == '(' || c == '[':
			depth++
			last = c
			j++
		case c == '}':
			if depth == 0 {
				return j + 1
			}
			depth--
			last = 'a'
			j++
		case c == ')' || c == ']':
			if depth > 0 {
				depth--
			}
			last = 'a'
			j++
		default:
			if c != ' ' && c != '\t' && !isLineTerminator(c) {
				if isTSIdentPart(c) || ((c == '+' || c == '-') && last == c) {
					// An operand, or the second `+`/`-` of a postfix `++`/`--`.
					last = 'a'
				} else {
					last = c
				}
			}
			j++
		}
	}
	return j
}

// interpolationRegexAllowed reports whether a `/` after the significant rune
// last (0 at the start) begins a regular expression literal rather than a
// division. A keyword before it (`typeof /x/`) is read as an operand, which
// only makes the scan skip fewer regex literals.
func interpolationRegexAllowed(last rune) bool {
	return last == 0 || strings.ContainsRune("(,=:[!&|?{};+-*%<>~^", last)
}

// isLineTerminator reports whether r ends a `//` comment: LF, CR, U+2028 and
// U+2029 are all ECMAScript line terminators.
func isLineTerminator(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029'
}

// regexFailMemo remembers the scan states (position, inside a character class
// or not) that a failed scanRegexLiteral walked through. The scan is
// deterministic, so a later scan that reaches one of them fails too; without
// this, a long line of unterminated `/[` candidates rescanned to the end of the
// line at every `/` (quadratic time on a source of the default size limit).
//
// It also carries an optional bound on template-literal nesting, for the
// dynamic-import check (assertNoDynamicImport): with limitTemplateDepth a
// template nested deeper than maxTemplateDepth ends the scan and sets
// templateDepthExceeded. The zero value is unbounded.
type regexFailMemo struct {
	seen [2][]bool

	limitTemplateDepth    bool
	maxTemplateDepth      int
	templateDepth         int
	templateDepthExceeded bool
}

func (m *regexFailMemo) visit(j int, inClass bool, n int) (alreadyFailed bool) {
	k := 0
	if inClass {
		k = 1
	}
	if m.seen[k] == nil {
		m.seen[k] = make([]bool, n+1)
	}
	if m.seen[k][j] {
		return true
	}
	m.seen[k][j] = true
	return false
}

// scanRegexLiteral attempts to scan a regular expression literal starting
// at runes[i] == '/'. It respects character classes (`[...]`), where an
// unescaped `/` does not terminate the literal, and returns
// (indexPastFlags, true) on success or (_, false) if this `/` cannot be
// parsed as a regex (e.g. it is unterminated before a line break).
//
// The tokenizer only moves forward, so a state visited by an earlier scan
// either led to a failure or lies inside a literal that was consumed; either
// way revisiting it means this scan fails too.
func scanRegexLiteral(runes []rune, i int, memo *regexFailMemo) (int, bool) {
	n := len(runes)
	j := i + 1
	inClass := false
	for j < n {
		if memo.visit(j, inClass, n) {
			return 0, false
		}
		c := runes[j]
		if c == '\n' {
			return 0, false
		}
		if c == '\\' && j+1 < n {
			j += 2
			continue
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		} else if c == '/' && !inClass {
			j++
			for j < n && isTSIdentPart(runes[j]) {
				j++
			}
			return j, true
		}
		j++
	}
	return 0, false
}

// regexAllowedAfter reports whether a `/` immediately following prev could
// start a regular expression literal, as opposed to being a division or
// division-assignment operator. It uses the same approximation real JS
// lexers use: a `/` starts a regex unless the previous significant token
// was something a value expression can end with (an identifier that isn't
// a keyword expecting a following expression, a number, a string/template,
// a regex, or a closing `)`/`]`).
func regexAllowedAfter(prev *tsToken) bool {
	if prev == nil {
		return true
	}
	switch prev.kind {
	case "number", "string", "regex":
		return false
	case "ident":
		return isRegexPrecedingKeyword(prev.text)
	case "punct":
		switch prev.text {
		case ")", "]":
			return false
		default:
			return true
		}
	}
	return true
}

// postfixIncDecBefore reports whether the last significant token is a postfix
// `++`/`--` (an operand on the same line before it), after which a `/`
// divides: `n++ / 2`. A prefix `++` cannot be followed by a regex literal, and
// a line break before the operator (`a\n++\n/re/`) makes it a prefix one.
func postfixIncDecBefore(tokens []tsToken, slashPos int) bool {
	k := len(tokens) - 1
	for k >= 0 && (tokens[k].kind == "space" || tokens[k].kind == "comment") {
		k--
	}
	if k < 0 || tokens[k].kind != "punct" || (tokens[k].text != "++" && tokens[k].text != "--") {
		return false
	}
	for k--; k >= 0; k-- {
		t := tokens[k]
		if t.kind == "space" || t.kind == "comment" {
			if strings.ContainsAny(t.text, "\n\r\u2028\u2029") {
				return false
			}
			continue
		}
		switch t.kind {
		case "number", "string", "regex":
			return true
		case "ident":
			return !isRegexPrecedingKeyword(t.text)
		case "punct":
			return t.text == ")" || t.text == "]"
		}
		return false
	}
	return false
}

// braceOpensExpression reports whether a `{` after prev opens an object
// literal (or type literal) rather than a block, so the matching `}` ends an
// operand and a following `/` divides.
func braceOpensExpression(prev *tsToken) bool {
	if prev == nil {
		return false
	}
	switch prev.kind {
	case "ident":
		return isRegexPrecedingKeyword(prev.text)
	case "punct":
		switch prev.text {
		case ")", ";", "}", "{", "=>", ">", "]":
			return false
		}
		return true
	}
	return false
}

// closesTypeArguments reports whether the `>` that ends tokens closes the
// type arguments of an instantiation expression (`id<T>`), after which a `/`
// is a division (TypeScript treats `/` as a binary operator there, so
// `a<b>/c/d` parses as `(a<b>) / c / d`).
func closesTypeArguments(tokens []tsToken) bool {
	depth := 1
	for k, steps := len(tokens)-2, 0; k >= 0 && steps < 256; k, steps = k-1, steps+1 {
		t := tokens[k]
		if t.kind == "space" || t.kind == "comment" {
			continue
		}
		if t.kind != "punct" {
			continue
		}
		switch t.text {
		case ">":
			depth++
		case ">>":
			depth += 2
		case "<":
			depth--
			if depth == 0 {
				for m := k - 1; m >= 0; m-- {
					if tokens[m].kind == "space" || tokens[m].kind == "comment" {
						continue
					}
					return tokens[m].kind == "ident" && !isRegexPrecedingKeyword(tokens[m].text)
				}
				return false
			}
		case ";", "=", "==", "===", "!=", "!==", "&&", "||", "??", "+", "-", "*", "/", "%",
			"<=", ">=", "+=", "-=", "{", "}", "(", ")":
			if t.text == "{" || t.text == "}" || t.text == "(" || t.text == ")" {
				continue
			}
			return false
		}
	}
	return false
}

var regexPrecedingKeywords = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true,
	"of": true, "new": true, "delete": true, "void": true, "throw": true,
	"case": true, "do": true, "else": true, "yield": true, "await": true,
}

func isRegexPrecedingKeyword(ident string) bool {
	return regexPrecedingKeywords[ident]
}

func isDigit(c rune) bool { return c >= '0' && c <= '9' }

// scanNumber scans a numeric literal (decimal, hex/octal/binary with a
// `0x`/`0o`/`0b` prefix, decimal point, exponent, numeric separators `_`,
// and a trailing BigInt `n` suffix) starting at runes[i].
func scanNumber(runes []rune, i int) int {
	n := len(runes)
	j := i
	if runes[j] == '0' && j+1 < n && (runes[j+1] == 'x' || runes[j+1] == 'X' || runes[j+1] == 'o' || runes[j+1] == 'O' || runes[j+1] == 'b' || runes[j+1] == 'B') {
		j += 2
		for j < n && (isHexDigit(runes[j]) || runes[j] == '_') {
			j++
		}
	} else {
		for j < n && (isDigit(runes[j]) || runes[j] == '_') {
			j++
		}
		if j < n && runes[j] == '.' {
			j++
			for j < n && (isDigit(runes[j]) || runes[j] == '_') {
				j++
			}
		}
		if j < n && (runes[j] == 'e' || runes[j] == 'E') {
			k := j + 1
			if k < n && (runes[k] == '+' || runes[k] == '-') {
				k++
			}
			if k < n && isDigit(runes[k]) {
				j = k
				for j < n && isDigit(runes[j]) {
					j++
				}
			}
		}
	}
	if j < n && runes[j] == 'n' {
		j++
	}
	return j
}

func isHexDigit(c rune) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// tsMultiCharOperators omits `>=`, `>>=` and `>>>=`: they lex as `>`, `>>` or
// `>>>` followed by `=`, because a type can end in `>` right before an
// assignment (`const x: Array<number>= []`). Joined back, the text is the same.
var tsMultiCharOperators = []string{
	"===", "!==", "**=", "<<=", "&&=", "||=", "??=",
	"=>", "...", "?.", "??", "**", "++", "--", "<<", ">>>", ">>", "&&", "||",
	"==", "!=", "<=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
}

func matchTSOperator(remaining []rune) string {
	for _, op := range tsMultiCharOperators {
		opRunes := []rune(op)
		if len(remaining) < len(opRunes) {
			continue
		}
		if string(remaining[:len(opRunes)]) == op {
			return op
		}
	}
	return ""
}

// isTSIdentStart reports whether c can start an identifier: ASCII letters,
// `_` and `$`, and any Unicode letter or letter number (ID_Start), so names
// like `café`, `π` or `変数` lex as one identifier.
func isTSIdentStart(c rune) bool {
	if c < 0x80 {
		return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	}
	return unicode.IsLetter(c) || unicode.Is(unicode.Nl, c)
}

// isTSIdentPart reports whether c can continue an identifier (ID_Continue plus
// the zero-width joiners ECMAScript allows).
func isTSIdentPart(c rune) bool {
	if c < 0x80 {
		return isTSIdentStart(c) || (c >= '0' && c <= '9')
	}
	return isTSIdentStart(c) || unicode.In(c, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc) || c == 0x200c || c == 0x200d
}

// isTSWhitespace reports whether c is ECMAScript whitespace or a line
// terminator: tab, vertical tab, form feed, space, no-break space, BOM, any
// other Zs character, and CR, LF, U+2028 and U+2029.
func isTSWhitespace(c rune) bool {
	switch c {
	case ' ', '\t', '\v', '\f', '\r', '\n', 0x00a0, 0xfeff, 0x2028, 0x2029:
		return true
	}
	return c > 0x7f && unicode.Is(unicode.Zs, c)
}
