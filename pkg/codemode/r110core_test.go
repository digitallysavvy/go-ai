package codemode

import (
	"fmt"
	"math/rand"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// r110coreOldAssertNoDynamicImport is assertNoDynamicImport as it was before
// the template nesting bound (round 109, d4aff43a1): the oracle of the
// differential test. It re-tokenizes every nested interpolation, so its cost
// is depth x size; the test feeds it only small programs.
func r110coreOldAssertNoDynamicImport(js string) error {
	tokens := tokenizeTS(js)
	var prevSignificant *tsToken
	offset := 0
	for i := range tokens {
		tok := &tokens[i]
		if tok.kind == "space" || tok.kind == "comment" {
			offset += len(tok.text)
			continue
		}
		if tok.kind == "ident" && tok.text == "import" &&
			!isMemberAccessDot(prevSignificant) &&
			nextSignificantIsOpenParen(tokens, i+1) {
			return dynamicImportError(offset)
		}
		if tok.kind == "string" && strings.HasPrefix(tok.text, "`") {
			for _, body := range templateInterpolations(tok.text) {
				if err := r110coreOldAssertNoDynamicImport(body); err != nil {
					return dynamicImportError(offset)
				}
			}
		}
		if tok.kind == "regex" && regexDynamicImport.MatchString(tok.text) {
			return dynamicImportError(offset)
		}
		prevSignificant = tok
		offset += len(tok.text)
	}
	return nil
}

var r110coreVocab = []string{
	"import", "import(", "import (", "import/**/(", "x", "y.import(", "a?.import(", "(", ")", "{", "}", "[", "]",
	"`", "${", "}", "'", "\"", "\\", "/", "//", "/*", "*/", "/[/]/", "/import(/", "\n", " ", ";", "=", "+", ".",
	"`a${", "}b`", "`${import('x')}`", "'import('", "\"${\"", "1", "x/2", "=>", "?", ":", " ", " ", "$", "{{", "}}",
}

// r110coreProgram builds a random program: nested templates mixed with
// strings, comments, regex literals and import calls, balanced or not.
func r110coreProgram(r *rand.Rand, depth int) string {
	var b strings.Builder
	for n := r.Intn(4); n >= 0; n-- {
		switch k := r.Intn(12); {
		case k < 3 || depth <= 0:
			b.WriteString(r110coreVocab[r.Intn(len(r110coreVocab))])
		case k < 6:
			b.WriteString("`" + r110coreVocabText(r) + "${" + r110coreProgram(r, depth-1) + "}" + r110coreVocabText(r) + "`")
		case k == 6:
			b.WriteString("`" + r110coreProgram(r, depth-1) + "`")
		case k == 7:
			b.WriteString("'" + r110coreVocabText(r) + "'")
		case k == 8:
			b.WriteString("/* " + r110coreVocabText(r) + " */")
		case k == 9:
			b.WriteString("(" + r110coreProgram(r, depth-1) + ")")
		case k == 10:
			b.WriteString("{" + r110coreProgram(r, depth-1) + "}")
		default:
			b.WriteString("import(" + r110coreProgram(r, depth-1) + ")")
		}
	}
	return b.String()
}

func r110coreVocabText(r *rand.Rand) string {
	var b strings.Builder
	for n := r.Intn(3); n > 0; n-- {
		b.WriteString(r110coreVocab[r.Intn(len(r110coreVocab))])
	}
	return b.String()
}

// The accepted and rejected sets and the error text (offset included) equal
// the pre-bound implementation for every program whose templates nest no
// deeper than the bound.
func TestR110coreAssertNoDynamicImportMatchesOldImplementation(t *testing.T) {
	r := rand.New(rand.NewSource(110))
	accepted, rejected, tooDeep := 0, 0, 0
	for i := 0; i < 20000; i++ {
		src := r110coreProgram(r, 1+r.Intn(5))
		want := r110coreOldAssertNoDynamicImport(src)
		got := assertNoDynamicImport(src)
		if got != nil && strings.Contains(got.Error(), "nested more than") {
			tooDeep++
			if want == nil && !strings.Contains(src, strings.Repeat("`", 2)) && strings.Count(src, "`") < 2*maxDynamicImportTemplateDepth {
				t.Fatalf("program %d %q nests fewer than %d templates: %v", i, src, maxDynamicImportTemplateDepth, got)
			}
			continue
		}
		if (want == nil) != (got == nil) || fmt.Sprintf("%v", want) != fmt.Sprintf("%v", got) {
			t.Fatalf("program %d %q: old %v, new %v", i, src, want, got)
		}
		if want == nil {
			accepted++
		} else {
			rejected++
		}
	}
	if tooDeep > 200 {
		t.Fatalf("%d of 20000 programs hit the nesting bound: the generator tests the bound, not the equality", tooDeep)
	}
	if accepted < 2000 || rejected < 2000 {
		t.Fatalf("the generator is one-sided: %d accepted, %d rejected", accepted, rejected)
	}
}

func r110coreNested(depth int, inner string) string {
	return strings.Repeat("`a${", depth) + inner + strings.Repeat("}b`", depth)
}

// Nesting up to the bound is accepted and an import call at the bottom is
// found; one level deeper is an error that is not the import error.
func TestR110coreTemplateNestingBound(t *testing.T) {
	n := maxDynamicImportTemplateDepth
	if err := assertNoDynamicImport(r110coreNested(n, "1")); err != nil {
		t.Fatalf("nesting %d: %v", n, err)
	}
	if err := assertNoDynamicImport(r110coreNested(n, "import('x')")); err == nil || !strings.Contains(err.Error(), "dynamic import") {
		t.Fatalf("import at nesting %d: %v", n, err)
	}
	err := assertNoDynamicImport(r110coreNested(n+1, "1"))
	if err == nil || !strings.Contains(err.Error(), "nested more than") {
		t.Fatalf("nesting %d: %v", n+1, err)
	}
	if old := r110coreOldAssertNoDynamicImport(r110coreNested(n+1, "1")); old != nil {
		t.Fatalf("the oracle rejects nesting %d: %v", n+1, old)
	}
}

// The dynamic-import check is linear on nested templates (before the bound:
// 18 KB took 1.2 s, 100 KB minutes). Load-independent: the checker's work is
// counted (bytes scanned plus tokens read, dynamicImportSteps), not timed.
//   - For 1 KB to 1 MB of adversarial nesting the steps are at most
//     2*(32+1) times the input size (each nesting level up to the bound
//     rescans at most the source once).
//   - Doubling the input at most doubles the steps (plus a constant).
//
// A wall-clock bound stays only as a backstop, ten times what an idle
// machine needs for the largest input.
func TestR110coreTemplateCostIsLinear(t *testing.T) {
	steps := func(src string, wantErr bool) int64 {
		var c atomic.Int64
		dynamicImportSteps.Store(&c)
		defer dynamicImportSteps.Store(nil)
		err := assertNoDynamicImport(src)
		if (err != nil) != wantErr {
			t.Fatalf("%d bytes: err = %v, want error %v", len(src), err, wantErr)
		}
		return c.Load()
	}
	flat := func(n int) string { return strings.Repeat("const t = `a${b}c${`d${e}`}`;\n", n/32) }
	shapes := map[string]struct {
		gen     func(n int) string
		wantErr bool
	}{
		"unterminated": {func(n int) string { return strings.Repeat("`${", n/3) }, true},
		"closed":       {func(n int) string { return r110coreNested(n/8, "1") }, true},
		"mixed":        {func(n int) string { return strings.Repeat("`a${`b${x+", n/10) }, true},
		"flat":         {flat, false},
	}
	const kb = 1 << 10
	started := time.Now()
	for name, sh := range shapes {
		prev := int64(0)
		for size := kb; size <= 1024*kb; size *= 2 {
			src := sh.gen(size)
			got := steps(src, sh.wantErr)
			if limit := int64(2*(maxDynamicImportTemplateDepth+1)) * int64(len(src)); got > limit {
				t.Fatalf("%s %d bytes: %d steps, more than %d (2*(bound+1) per byte)", name, len(src), got, limit)
			}
			if prev > 0 && got > 2*prev+4096 {
				t.Fatalf("%s: doubling to %d bytes took %d steps after %d (more than double + 4096)", name, len(src), got, prev)
			}
			prev = got
		}
	}
	// backstop only: a 1 MB scan of every shape takes well under a second idle
	if d := time.Since(started); d > 10*time.Second {
		t.Errorf("the whole sweep took %v", d)
	}
}

// r110coreOldCheckBracketBalance is checkBracketBalance before f409ab756
// (round 109), recovering the index panic it had on an emptied stack.
func r110coreOldCheckBracketBalance(tokens []tsToken) (panicked bool, err error) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	stack := []string{"{"}
	for _, t := range tokens {
		if t.kind == "string" && strings.HasPrefix(t.text, "`") && templateNestingDepth(t.text) > maxStripNesting {
			return false, fmt.Errorf("codemode: template literals nested deeper than %d in TypeScript source", maxStripNesting)
		}
		if t.kind != "punct" {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			stack = append(stack, t.text)
			if len(stack) > maxStripNesting+1 {
				return false, fmt.Errorf("codemode: brackets nested deeper than %d in TypeScript source", maxStripNesting)
			}
		case ")", "]", "}":
			want := map[string]string{")": "(", "]": "[", "}": "{"}[t.text]
			if n := len(stack); n == 0 || stack[n-1] != want {
				return false, fmt.Errorf("codemode: unbalanced %q in TypeScript source", t.text)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 1 {
		return false, fmt.Errorf("codemode: unbalanced %q in TypeScript source", stack[len(stack)-1])
	}
	return false, nil
}

// For every program that never closes more brackets than it opened (an
// ordinary program: no leading `}`), checkBracketBalance gives the result and
// message it gave before f409ab756; for the others it never panics.
func TestR110coreCheckBracketBalanceMatchesOldOnOrdinaryPrograms(t *testing.T) {
	r := rand.New(rand.NewSource(1109))
	ordinary, other := 0, 0
	for i := 0; i < 20000; i++ {
		src := r110coreProgram(r, 1+r.Intn(4))
		tokens := tokenizeTS(src)
		depth, underflow := 0, false
		for _, tok := range tokens {
			if tok.kind != "punct" {
				continue
			}
			switch tok.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
				if depth < 0 {
					underflow = true
				}
			}
		}
		got := checkBracketBalance(tokens)
		if underflow {
			other++
			continue
		}
		ordinary++
		panicked, want := r110coreOldCheckBracketBalance(tokens)
		if panicked || fmt.Sprint(want) != fmt.Sprint(got) {
			t.Fatalf("program %q: old %v (panicked %v), new %v", src, want, panicked, got)
		}
	}
	if ordinary < 3000 || other < 500 {
		t.Fatalf("the generator is one-sided: %d ordinary, %d with a closing bracket first", ordinary, other)
	}
}
