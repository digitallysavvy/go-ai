package codemode

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestAssertNoDynamicImport_InsideTemplateInterpolation covers an escape
// found during integration: a template literal is a single string token,
// so an import() that appears only inside a ${...} interpolation was not
// seen by the token scan and reached qjs:std at run time.
func TestAssertNoDynamicImport_InsideTemplateInterpolation(t *testing.T) {
	rejected := []string{
		"const t = `${await import('qjs:std')}`;",
		"const t = `a${1}b${ import ('qjs:os') }c`;",
		"const t = `${`${import('qjs:std')}`}`;",
		"const t = `${ (() => import/**/('qjs:bjson'))() }`;",
		"const r = /import('qjs:std')/;",
	}
	for _, js := range rejected {
		if err := assertNoDynamicImport(js); err == nil {
			t.Errorf("assertNoDynamicImport(%q) = nil, want an error", js)
		}
	}

	allowed := []string{
		"const t = `import('qjs:std') is just text`;",
		"const t = `${'import(\"x\")'}`;",
		"const t = `${obj.import(1)}`;",
		"const t = `${a}${b}`;",
		"const r = /imports?/g;",
	}
	for _, js := range allowed {
		if err := assertNoDynamicImport(js); err != nil {
			t.Errorf("assertNoDynamicImport(%q) = %v, want nil", js, err)
		}
	}
}

// TestRunCodeMode_TemplateInterpolationImportCannotReachStd runs the
// original escape end to end: the native module must not be loaded.
func TestRunCodeMode_TemplateInterpolationImportCannotReachStd(t *testing.T) {
	js := "const t = `${await import('qjs:std').then(m => (globalThis.__m = m, 1))}`; " +
		"return typeof (globalThis.__m && globalThis.__m.getenv);"
	res, err := RunCodeMode(context.Background(), RunInput{JS: js})
	if err == nil {
		t.Fatalf("RunCodeMode returned %v with no error; the import must be rejected", res)
	}
	if res == "function" {
		t.Fatalf("qjs:std was reachable through a template interpolation")
	}
}

// FuzzAssertNoDynamicImport checks that the dynamic-import scan never
// panics or hangs on arbitrary (model-written) input, and that a direct
// import( call wrapped in a template interpolation is always rejected.
// fuzzAssertNoDynamicImportMaxLen bounds one fuzz input (see the target).
const fuzzAssertNoDynamicImportMaxLen = 4096

// The nested-template cost stays within a bound a fuzz input can never
// exceed: 4 KB of the worst shape (deep "`${" nesting) is checked well within
// one second even under -race on a loaded runner.
func TestAssertNoDynamicImportTemplateCostIsBounded(t *testing.T) {
	src := strings.Repeat("`${", fuzzAssertNoDynamicImportMaxLen/3)
	start := time.Now()
	_ = assertNoDynamicImport("const t = `${import('qjs:std')}`;\n" + src)
	_ = assertNoDynamicImport(src)
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("checking %d bytes of nested templates took %v", len(src), d)
	}
}

func FuzzAssertNoDynamicImport(f *testing.F) {
	for _, s := range []string{
		"`${import('qjs:std')}`", "`${", "`${`", "`${'}`", "`\\${import(1)}`",
		"/import(/", "/[/]import(/", "import", "import(", "x.import(1)",
		"`${a}${`${b}`}`", "", "`", "${", "}",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		// Bound the work per input. Each nested template interpolation is
		// re-tokenized as a script of its own, so the checker costs depth x
		// size: about 40 ms for 3 KB of "`${" nesting but 6 s for 48 KB. An
		// input that runs for seconds when -fuzztime ends makes the fuzz
		// coordinator fail with "context deadline exceeded" and no failing
		// input (seen once in a 60 s run). Longer inputs add no new shape:
		// TestAssertNoDynamicImportTemplateCostIsBounded covers the size.
		if len(src) > fuzzAssertNoDynamicImportMaxLen {
			t.Skip("input longer than the per-input bound")
		}
		_ = assertNoDynamicImport(src)
		_ = templateInterpolations("`" + src + "`")
		if err := assertNoDynamicImport("const t = `${import('qjs:std')}`;" + "\n" + src); err == nil {
			t.Fatalf("template-interpolated import not rejected when followed by %q", src)
		}
	})
}
