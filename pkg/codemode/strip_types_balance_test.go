package codemode

import (
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestStripTypeScriptAnnotations_BracketTable drives adversarial and
// unbalanced input through the public entry point. The reference is Node's
// stripTypeScriptTypes on the wrapper `async function __runUser__(){\n<src>\n}`
// (run package, dist/utils/source-cache.js#stripSnippetTypes, see
// strip_types.go): a throw there means stripSnippetTypes returns the snippet
// unmodified, which is what every wantErr case here must also return. The
// expectations were produced by running Node 24 on each input.
func TestStripTypeScriptAnnotations_BracketTable(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantErr bool // Node throws: the stripper reports an error and returns src
	}{
		// Unbalanced closers and openers of each kind.
		{"lone close brace", "}", true},
		{"lone close paren", ")", true},
		{"lone close bracket", "]", true},
		{"two close braces", "} }", true},
		{"close brace then open paren", "} (", true},
		{"close brace then call", "}(", true},
		{"close brace paren", "})", true},
		{"close close open", "}}{", true},
		{"close open close close", "}{ }}", true},
		{"open brace", "{", true},
		{"open paren", "(", true},
		{"open bracket", "[", true},
		{"bracket brace", "[}", true},
		{"paren bracket", "(]", true},
		{"brace paren", "{)", true},
		{"ident close paren", "a)", true},
		{"ident close bracket", "a]", true},
		{"ident close brace", "a}", true},
		{"crossed", "[(])", true},
		{"crossed braces", "{[}]", true},
		{"doubled crossed", "((]]", true},
		{"cast then close", "x = a as T);", true},
		{"cast open paren", "x = (a as T", true},
		{"typed then close", "let x: number = 1; }", true},
		{"close brace colon", "} x: number", true},
		{"empty substitution", "`${}`", true},
		{"unclosed substitution", "`${", true},
		{"substitution close", "`${(}`", true},
		{"nested substitution unclosed", "`${`${}`", true},
		// Valid: a leading `}` closes the wrapper body and `{` reopens it.
		{"close then open", "}{", false},
		{"close newline open", "}\r\n{", false},
		// Empty, whitespace, CRLF.
		{"empty", "", false},
		{"spaces", "   ", false},
		{"line breaks", "\n\t\r\n", false},
		{"crlf close", "a\r\n}\r\n", true},
		// Brackets inside strings, templates, comments and regex literals.
		{"string close", "'}'", false},
		{"dq string close", "\"}\"", false},
		{"template close", "`}`", false},
		{"template string in substitution", "`${'}'}`", false},
		{"template object in substitution", "`${ { a: 1 } }`", false},
		{"line comment", "// }", false},
		{"block comment", "/* } */", false},
		{"regex close", "/} /", false},
		{"regex class", "x = /[}]/", false},
		{"regex flag", "x = /}/g", false},
		// Unterminated string / comment / template / regex.
		{"unterminated string", "'unterminated }", true},
		{"unterminated template", "`unterminated }", true},
		{"unterminated block comment", "/* unterminated }", true},
		{"unterminated line comment", "// unterminated }", false},
		{"unterminated regex", "/unterminated regex }", true},
		// NUL bytes and invalid UTF-8.
		{"nul close", "\x00}", true},
		{"close nul", "}\x00", true},
		{"nul inside", "a\x00b", false},
		{"invalid utf8 close", "\xff}", true},
		{"truncated utf8 open", "\xc3(", true},
		// Ordinary input still strips.
		{"plain", "const x = 1;\r\nlet y = 'a';\r\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := stripTypeScriptAnnotations(tc.src)
			if tc.wantErr && err == nil {
				// Node rejects these; the Go stripper may only skip the error
				// when it still returns the source unmodified.
				if out != tc.src {
					t.Fatalf("Node rejects %q; got (%q, nil), want the source unmodified", tc.src, out)
				}
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Node accepts %q; got error %v", tc.src, err)
			}
			if err != nil && out != tc.src {
				t.Fatalf("on error the source must come back unmodified: got %q for %q", out, tc.src)
			}
			if err != nil && strings.Contains(err.Error(), "panicked") {
				t.Fatalf("stripper panicked on %q: %v", tc.src, err)
			}
			if !tc.wantErr && utf8.ValidString(tc.src) && out != tc.src {
				t.Fatalf("plain input %q changed to %q", tc.src, out)
			}
			// The unchecked core must not panic either (the fuzz target calls it).
			if p := uncheckedPanic(tc.src); p != nil {
				t.Fatalf("unchecked core panicked on %q: %v", tc.src, p)
			}
		})
	}
}

// uncheckedPanic returns what the unchecked core panics with, or nil.
func uncheckedPanic(src string) (p interface{}) {
	defer func() { p = recover() }()
	_, _ = stripTypeScriptAnnotationsUnchecked(src)
	return nil
}

// TestStripTypeScriptAnnotations_LoneCloseBraceErrors pins the exact crash of
// the fuzz finding (input "}", index out of range [-1] in checkBracketBalance):
// the public call and the unchecked core both return the balance error.
func TestStripTypeScriptAnnotations_LoneCloseBraceErrors(t *testing.T) {
	out, err := stripTypeScriptAnnotationsUnchecked("}")
	if err == nil || !strings.Contains(err.Error(), "unbalanced") || out != "}" {
		t.Fatalf("unchecked = (%q, %v), want (\"}\", unbalanced error)", out, err)
	}
	out, err = stripTypeScriptAnnotations("}")
	if err == nil || strings.Contains(err.Error(), "panicked") || out != "}" {
		t.Fatalf("public = (%q, %v), want (\"}\", unbalanced error)", out, err)
	}
}

// TestCheckBracketBalance_Tokens covers the balance checker's final state:
// the wrapper's trailing `}` must close a `{`.
func TestCheckBracketBalance_Tokens(t *testing.T) {
	for _, tc := range []struct {
		src     string
		wantErr bool
	}{
		{"", false}, {"{}", false}, {"}{", false}, {"}", true}, {"}}", true},
		{"} (", true}, {"}[", true}, {"}{(", true}, {"(", true}, {"{", true},
	} {
		err := checkBracketBalance(tokenizeTS(tc.src))
		if (err != nil) != tc.wantErr {
			t.Errorf("checkBracketBalance(%q) = %v, wantErr %v", tc.src, err, tc.wantErr)
		}
	}
}

// TestStripTypeScriptAnnotations_Large runs the extreme sizes: 100,000-deep
// nesting of every bracket kind (over maxStripNesting: left unmodified, no
// stack overflow, bounded time) and a 5 MB source (linear time). Node also
// returns the source unmodified for the deep inputs (it throws on the
// unbalanced ones and exceeds its parser's stack on the balanced ones).
// r116stripAllocPerByte bounds the bytes the stripper allocates per byte of
// source in TestStripTypeScriptAnnotations_Large (one token record per
// character in the worst case, plus the output copy).
const r116stripAllocPerByte = 400

func TestStripTypeScriptAnnotations_Large(t *testing.T) {
	const deep = 100000
	cases := map[string]string{
		"open parens":     strings.Repeat("(", deep),
		"close braces":    strings.Repeat("}", deep),
		"nested parens":   strings.Repeat("(", deep) + strings.Repeat(")", deep),
		"nested brackets": strings.Repeat("[", deep) + strings.Repeat("]", deep),
		"nested braces":   strings.Repeat("{", deep) + strings.Repeat("}", deep),
		"nested template": strings.Repeat("`${", deep) + strings.Repeat("}`", deep),
		"5MB plain":       strings.Repeat("const x = 1; // }\n", 5<<20/18+1),
		"5MB closers":     strings.Repeat("}", 5<<20),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			// No wall-clock bound (under -race on a loaded machine the 5 MB
			// cases take tens of seconds; a hang is caught by the test
			// timeout, and linear CPU growth is measured by
			// TestStripTypeScriptBoundedOnAdversarialInput). The bound is on
			// work: the bytes allocated stay a fixed multiple of the input.
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			out, err := stripTypeScriptAnnotations(src)
			runtime.ReadMemStats(&after)
			if out != src {
				t.Fatalf("%s: output differs from the source (%d vs %d bytes)", name, len(out), len(src))
			}
			if err != nil && strings.Contains(err.Error(), "panicked") {
				t.Fatalf("%s: %v", name, err)
			}
			alloc := after.TotalAlloc - before.TotalAlloc
			t.Logf("%s: %d bytes in, %d bytes allocated (%.1f per byte)", name, len(src), alloc, float64(alloc)/float64(len(src)))
			if limit := uint64(r116stripAllocPerByte * len(src)); alloc > limit {
				t.Fatalf("%s: %d bytes allocated for %d bytes of source, over %d (%d per byte)", name, alloc, len(src), limit, r116stripAllocPerByte)
			}
		})
	}
}
