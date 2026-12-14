package codemode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// Round 118 harness: the stripper's output must be byte-identical to the
// previous stripper's over a generated corpus (valid UTF-8 with multi-byte
// runes, invalid UTF-8, every literal kind). The corpus is seeded; the digest
// logged here was computed on the round-116 export (5062f755e) and on this
// tree: the test pins the digest and checks the token invariants that make the
// substring tokens equal the rune-built ones.

var r118hVocab = []string{
	"const a: number = 1;", "function f<T>(x: T, y?: string): T { return x as T; }", "interface I { a: string; b?: number }",
	"let s = `t ${a + 1} é世`;", "// note é\n", "/* c\n 世 */", "const re = /ab+c/g;", "x = a / b / c;", "a++ / 2",
	"class C { private x!: number; m(a: number): void {} }", "type U = 'a' | \"b\" | `c`;", "enum E { A, B = 2 }",
	"'str\\'ing'", "\"é\\u00e9\"", "0x1F + 1e3 + .5", "   \t\r\n", "\U0001F600", "ident世界 = 1", "a?.b ?? c", "x => y",
	"`a${`b${c}`}`", "/[/]/.test(x)", "<T,>(a: T) => a", "declare module 'x' {}", "namespace N { export const a = 1 }", "abstract class A {}",
	"a as unknown as string", "let x: Array<Map<string, number>> = [];", "\\", "@", "#", "\x00", "\u200b", "\xef\xbb\xbf",
}

func r118hCorpus(seed int64, n int) []string {
	rng := rand.New(rand.NewSource(seed))
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		var b strings.Builder
		for k := rng.Intn(12) + 1; k > 0; k-- {
			b.WriteString(r118hVocab[rng.Intn(len(r118hVocab))])
			if rng.Intn(3) == 0 {
				b.WriteByte(' ')
			}
			if rng.Intn(5) == 0 {
				b.WriteByte('\n')
			}
		}
		s := b.String()
		switch rng.Intn(6) {
		case 0: // invalid UTF-8: overwrite or insert raw bytes
			bs := []byte(s)
			for j := rng.Intn(3) + 1; j > 0 && len(bs) > 0; j-- {
				bs[rng.Intn(len(bs))] = byte(0x80 + rng.Intn(0x80))
			}
			s = string(bs)
		case 1: // truncate (possibly mid-rune, mid-literal)
			if len(s) > 0 {
				s = s[:rng.Intn(len(s))]
			}
		}
		out = append(out, r118hStableRunes(s))
	}
	return out
}

// r118hStableRunes replaces every rune from U+2EBF0 on with U+FFFD. The
// mutations above can compose a rune from random bytes; the planes from there
// on are where the Unicode versions of different Go releases disagree on
// whether a code point is a letter (U+32600 is not one in Go 1.26's tables, is
// one in Go 1.27's), which changes the token kind the stripper gives it and so
// the digest. Invalid bytes stay as they are.
func r118hStableRunes(s string) string {
	for i, r := range s {
		if r < 0x2EBF0 || r == utf8.RuneError {
			continue
		}
		var b strings.Builder
		b.WriteString(s[:i])
		for j, r := range s[i:] {
			if r >= 0x2EBF0 {
				b.WriteRune(utf8.RuneError)
			} else if r == utf8.RuneError {
				_, size := utf8.DecodeRuneInString(s[i+j:])
				b.WriteString(s[i+j : i+j+size])
			} else {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	return s
}

func TestR118harnessStripDigest(t *testing.T) {
	h := sha256.New()
	cases := 0
	for _, src := range r118hCorpus(118, 30000) {
		out, err := stripTypeScriptAnnotations(src)
		_, _ = fmt.Fprintf(h, "%s|%s|%v\n", strconv.QuoteToASCII(src), strconv.QuoteToASCII(out), err)
		toks := tokenizeTS(src)
		for _, tk := range toks {
			_, _ = fmt.Fprintf(h, "%s:%s:%d;", tk.kind, strconv.QuoteToASCII(tk.text), tk.pos)
		}
		cases++
	}
	got := hex.EncodeToString(h.Sum(nil))
	// Computed with the round-116 stripper (export of 5062f755e) over the same
	// corpus. The text is quoted with QuoteToASCII: %q prints a rune as itself
	// when the release's Unicode tables call it printable (U+32600 is not on
	// Go 1.26, is on Go 1.27), which would make the digest depend on the Go
	// release.
	const want = "5f7a5d13dbbc14262d52a52795e2dc311bc3f33082855fc305c34b4c1e683917"
	if got != want {
		t.Fatalf("stripper output / tokens differ from the previous stripper over %d cases: digest %s", cases, got)
	}
}
