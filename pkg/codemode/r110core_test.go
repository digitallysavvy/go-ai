package codemode

import (
	"fmt"
	"math/rand"
	"strings"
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
// 18 KB took 1.2 s, 100 KB minutes). Load-independent form (it failed once on
// a wall-clock bound under load): every cost is the fastest of three runs,
// compared with costs measured in the same run.
//   - Quadrupling an adversarial input at most multiplies the cost by 8
//     (linear: 4; the quadratic checker: 16 or more).
//   - 1 MB of adversarial nesting costs at most 64 times an ordinary 1 MB
//     program with shallow templates (the bound allows at most 32 passes).
//
// Both sides of each ratio are measured back to back, so machine load
// scales both.
func TestR110coreTemplateCostIsLinear(t *testing.T) {
	best := func(src string, wantErr bool) time.Duration {
		var min time.Duration
		for i := 0; i < 3; i++ {
			start := time.Now()
			err := assertNoDynamicImport(src)
			d := time.Since(start)
			if (err != nil) != wantErr {
				t.Fatalf("%d bytes: err = %v, want error %v", len(src), err, wantErr)
			}
			if i == 0 || d < min {
				min = d
			}
		}
		if min <= 0 {
			min = time.Microsecond
		}
		return min
	}
	const mb = 1 << 20
	flat := func(n int) string { return strings.Repeat("const t = `a${b}c${`d${e}`}`;\n", n/32) }
	shapes := map[string]func(n int) string{
		"unterminated": func(n int) string { return strings.Repeat("`${", n/3) },
		"closed":       func(n int) string { return r110coreNested(n/8, "1") },
		"mixed":        func(n int) string { return strings.Repeat("`a${`b${x+", n/10) },
	}
	for name, gen := range shapes {
		small, large := best(gen(mb/4), true), best(gen(mb), true)
		if r := float64(large) / float64(small); r > 8 {
			t.Errorf("%s: 4x the input took %.1fx the time (%v -> %v); linear is 4x", name, r, small, large)
		}
		base := best(flat(mb), false)
		if r := float64(large) / float64(base); r > 64 {
			t.Errorf("%s: 1 MB took %.1fx an ordinary 1 MB program (%v vs %v); the 32-level bound allows 32 passes", name, r, large, base)
		}
	}
	// An ordinary program is linear too.
	if small, large := best(flat(mb/4), false), best(flat(mb), false); float64(large)/float64(small) > 8 {
		t.Errorf("flat program: 4x the input took %.1fx the time (%v -> %v)", float64(large)/float64(small), small, large)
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
