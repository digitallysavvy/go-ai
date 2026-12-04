package codemode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"
	"testing"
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
		out = append(out, s)
	}
	return out
}

func TestR118harnessStripDigest(t *testing.T) {
	h := sha256.New()
	cases := 0
	for _, src := range r118hCorpus(118, 30000) {
		out, err := stripTypeScriptAnnotations(src)
		_, _ = fmt.Fprintf(h, "%q|%q|%v\n", src, out, err)
		toks := tokenizeTS(src)
		for _, tk := range toks {
			_, _ = fmt.Fprintf(h, "%s:%q:%d;", tk.kind, tk.text, tk.pos)
		}
		cases++
	}
	got := hex.EncodeToString(h.Sum(nil))
	// Computed with the round-116 stripper (export of 5062f755e) over the same corpus.
	const want = "656fca88738c68d51afecb8f53b3eb85eb27a383d21c27d0f90fc3e1a981baec"
	if got != want {
		t.Fatalf("stripper output / tokens differ from the previous stripper over %d cases: digest %s", cases, got)
	}
}
