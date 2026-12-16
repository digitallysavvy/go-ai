package main

import (
	"strings"
	"testing"
)

func TestParseRegressionTest(t *testing.T) {
	for _, tc := range []struct{ spec, module, dir, run string }{
		{"pkg/ai.TestFoo", "", "./pkg/ai", "^TestFoo$"},
		{"pkg/providers/openai/responses.TestBar_Baz", "", "./pkg/providers/openai/responses", "^TestBar_Baz$"},
		{"pkg/ai.TestFoo/some case", "", "./pkg/ai", "^TestFoo$/^some case$"},
		{"github.com/x/go-ai/pkg/ai.TestFoo", "github.com/x/go-ai", "./pkg/ai", "^TestFoo$"},
		{"  pkg/a.b/c.TestX ", "", "./pkg/a.b/c", "^TestX$"},
	} {
		dir, run, err := ParseRegressionTest(tc.spec, tc.module)
		if err != nil || dir != tc.dir || run != tc.run {
			t.Errorf("%q: dir %q run %q err %v, want %q %q", tc.spec, dir, run, err, tc.dir, tc.run)
		}
	}
	for _, bad := range []string{"pkg/ai", "pkg/ai.foo", "TestFoo", "pkg/ai.Test Foo"} {
		if _, _, err := ParseRegressionTest(bad, ""); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestClassifyRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
		out  string
		want RunOutcome
	}{
		{"pass", true, "=== RUN   TestX\n--- PASS: TestX (0.00s)\nPASS\nok  \tpkg/a\t0.01s\n", OutPass},
		{"assertion", false, "=== RUN   TestX\n    x_test.go:9: got 1\n--- FAIL: TestX (0.00s)\nFAIL\nFAIL\tpkg/a\t0.01s\n", OutFail},
		{"panic", false, "--- FAIL: TestX (0.00s)\npanic: boom\n", OutFail},
		{"timeout", false, "panic: test timed out after 1s\nrunning tests:\n\tTestOther (1s)\n\tTestX (1s)\n\nFAIL\tpkg/a\t1.0s\n", OutFail},
		{"unattributed timeout", false, "panic: test timed out after 1s\nFAIL\tpkg/a\t1.0s\n", OutNotRun},
		{"unattributed panic", false, "=== RUN   TestX\npanic: boom\nFAIL\tpkg/a\t0.1s\n", OutNotRun},
		{"package fails after test passes", false, "--- PASS: TestX (0.00s)\nFAIL\tpkg/a\t0.1s\n", OutNotRun},
		{"build error", false, "# pkg/a [pkg/a.test]\npkg/a/x_test.go:9:2: undefined: helper\nFAIL\tpkg/a [build failed]\n", OutBuild},
		{"setup failed", false, "FAIL\tpkg/a [setup failed]\n", OutBuild},
		{"no tests", true, "testing: warning: no tests to run\nPASS\nok  \tpkg/a\t0.01s [no tests to run]\n", OutNoTest},
		{"skipped", true, "=== RUN   TestX\n--- SKIP: TestX (0.00s)\nPASS\nok  \tpkg/a\t0.01s\n", OutSkip},
		{"skip with package failure", false, "--- SKIP: TestX (0.00s)\nFAIL\tpkg/a\t0.01s\n", OutNotRun},
		{"other test passes", true, "--- PASS: TestOther (0.00s)\nok  \tpkg/a\t0.01s\n", OutNoTest},
		{"nothing at all", false, "go: cannot find main module\n", OutNotRun},
	} {
		if got := ClassifyRun(tc.ok, tc.out, "^TestX$"); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestClassifyRunSubtest(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   RunOutcome
	}{
		{"--- PASS: TestX (0.00s)\n    --- PASS: TestX/case (0.00s)\n", OutPass},
		{"--- PASS: TestX (0.00s)\n    --- SKIP: TestX/case (0.00s)\n", OutSkip},
		{"--- PASS: TestX (0.00s)\n    --- SKIP: TestX/case2 (0.00s)\n", OutNoTest},
		{"--- SKIP: TestX (0.00s)\n", OutSkip},
	} {
		if got := ClassifyRun(true, tc.output, "^TestX$/^case$"); got != tc.want {
			t.Errorf("%q classified as %v, want %v", tc.output, got, tc.want)
		}
	}
}

func TestClassifyRunSubtestFailure(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   RunOutcome
	}{
		{"=== RUN   TestX\n--- FAIL: TestX (0.00s)\nFAIL\tpkg/a\t0.1s\n", OutNotRun},
		{"--- FAIL: TestX (0.00s)\n    --- PASS: TestX/case (0.00s)\n", OutNotRun},
		{"--- FAIL: TestX (0.00s)\n    --- FAIL: TestX/case2 (0.00s)\n", OutNotRun},
		{"--- FAIL: TestX (0.00s)\n    --- FAIL: TestX/case (0.00s)\n", OutFail},
		{"panic: test timed out after 1s\nrunning tests:\n\tTestX (1s)\n", OutNotRun},
		{"panic: test timed out after 1s\nrunning tests:\n\tTestX/case (1s)\n", OutFail},
		{"panic: test timed out after 1s\nrunning tests:\n\tTestX/case/nested (1s)\n", OutFail},
	} {
		if got := ClassifyRun(false, tc.output, "^TestX$/^case$"); got != tc.want {
			t.Errorf("%q classified as %v, want %v", tc.output, got, tc.want)
		}
	}
}

func TestClassifyRunQuotedSubtest(t *testing.T) {
	_, run, err := ParseRegressionTest("pkg/a.TestX/case.[1]+$", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := ClassifyRun(true, "    --- PASS: TestX/case.[1]+$ (0.00s)\n", run); got != OutPass {
		t.Errorf("quoted subtest classified as %v, want pass", got)
	}
}

func TestJudge(t *testing.T) {
	for _, tc := range []struct {
		without, with RunOutcome
		declared      bool
		want          Verdict
	}{
		{OutFail, OutPass, false, VerdictProven},
		{OutPass, OutPass, false, VerdictNotFailing},
		{OutBuild, OutPass, false, VerdictBuild},
		{OutBuild, OutPass, true, VerdictCompileDeclared},
		{OutFail, OutFail, false, VerdictBroken},
		{OutNoTest, OutNoTest, false, VerdictNoTest},
		{OutFail, OutNoTest, false, VerdictNoTest},
		{OutNotRun, OutPass, false, VerdictError},
		{OutSkip, OutPass, false, VerdictSkipped},
		{OutFail, OutSkip, false, VerdictSkipped},
		{OutBuild, OutSkip, true, VerdictSkipped},
		{OutSkip, OutFail, false, VerdictBroken},
	} {
		if got := Judge(tc.without, tc.with, tc.declared); got != tc.want {
			t.Errorf("Judge(%v, %v, %v) = %q, want %q", tc.without, tc.with, tc.declared, got, tc.want)
		}
	}
	if !VerdictProven.OK() || !VerdictCompileDeclared.OK() || VerdictNotFailing.OK() || VerdictBuild.OK() || VerdictSkipped.OK() {
		t.Error("only PROVEN and COMPILE (declared) pass")
	}
}

func TestRestorePlan(t *testing.T) {
	ns := "M\tpkg/a/a.go\nA\tpkg/a/new.go\nM\tpkg/a/a_test.go\nA\tpkg/a/testdata/x.json\nD\tpkg/a/old.go\nM\tdocs/x.md\n"
	got := RestorePlan(ns)
	want := []FileOp{{"pkg/a/a.go", false}, {"pkg/a/new.go", true}, {"pkg/a/old.go", false}, {"docs/x.md", false}}
	if len(got) != len(want) {
		t.Fatalf("plan = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("op %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestTrailerKeysDoNotCollide(t *testing.T) {
	c := Commit{SHA: "abcdef0123456", Subject: "fix: x", Message: "fix: x\n\nRegression-Test: pkg/a.TestX\nRegression-Test-Compile: new helper\n"}
	if n := len(trailers(c, "Regression-Test")); n != 1 {
		t.Errorf("Regression-Test trailers = %d, want 1", n)
	}
	if n := len(trailers(c, "Regression-Test-Compile")); n != 1 {
		t.Errorf("Regression-Test-Compile trailers = %d, want 1", n)
	}
}

func TestRevertReport(t *testing.T) {
	rows := []RevertRow{
		{Commit: "abc", Subject: "fix a|b", Test: "pkg/a.TestA", Without: OutFail, With: OutPass, Verdict: VerdictProven},
		{Commit: "def", Subject: "fix c", Test: "pkg/c.TestC", Without: OutPass, With: OutPass, Verdict: VerdictNotFailing, Detail: "output"},
	}
	rep := RevertReport(rows, []string{"123 fix: d"})
	for _, want := range []string{"| abc fix a/b | pkg/a.TestA | fail | pass | PROVEN |", "NOT PROVEN: the test passes without the fix", "Warning:", "123 fix: d"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
	if !strings.Contains(RevertReport(nil, nil), "carries a `Regression-Test:`") {
		t.Error("empty report")
	}
}

// fatalOutput is the shape of `go test -v` output when the runtime throws
// (here a stack overflow, reproduced with go1.27.4): no test result line,
// the crashing goroutine first, frames elided in the middle.
func fatalOutput(runs []string, frame string) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString("=== RUN   " + r + "\n")
	}
	b.WriteString("runtime: goroutine stack exceeds 1000000000-byte limit\n" +
		"runtime: sp=0x4ff1778703a0 stack=[0x4ff177870000, 0x4ff197870000]\n" +
		"fatal error: stack overflow\n\n" +
		"runtime stack:\nruntime.throw({0x102ed78a6?, 0x102df6f84?})\n\t/go/src/runtime/panic.go:1245 +0x38\n\n" +
		"goroutine 36 gp=0x4ff1578025a0 m=0 mp=0x10306c700 [running]:\n" +
		"pkg/a.walk(0x4ff157812078?, 0x1ffffbb?)\n\t/src/pkg/a/x_test.go:7 +0x68\n" +
		"pkg/a.walk(...)\n\t/src/pkg/a/x_test.go:7\n" +
		"...33554268 frames elided...\n" +
		"pkg/a.walk(0x4ff157809758?, 0x102e81488?)\n\t/src/pkg/a/x_test.go:7 +0x38\n" +
		frame + "\n\t/src/pkg/a/x_test.go:14 +0x2c\n" +
		"testing.tRunner(0x4ff15786c488, 0x4ff15781a340)\n\t/go/src/testing/testing.go:2195 +0xc4\n" +
		"created by testing.(*T).Run in goroutine 35\n\t/go/src/testing/testing.go:2260 +0x3b8\n\n" +
		"goroutine 1 gp=0x4ff1576fa1e0 m=nil [chan receive]:\n" +
		"pkg/a.TestX(0x4ff15786c248)\n\t/src/pkg/a/x_test.go:14 +0xa8\n" +
		"testing.tRunner(0x4ff15786c248, 0x103043878)\n\t/go/src/testing/testing.go:2195 +0xc4\n\n" +
		"FAIL\tpkg/a\t2.783s\nFAIL\n")
	return b.String()
}

// A fatal runtime error on the selected test's goroutine is that test's
// failure (6b5a2261b: an unguarded cycle overflowed the stack without the
// fix); anywhere else it stays "not run".
func TestClassifyRunFatalError(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  string
		out  string
		want RunOutcome
	}{
		{"in the test", "^TestX$", fatalOutput([]string{"TestX"}, "pkg/a.TestX(0x4ff15786c488?)"), OutFail},
		{"in a subtest of the test", "^TestX$", fatalOutput([]string{"TestX", "TestX/case"}, "pkg/a.TestX.func1(0x4ff15786c488?)"), OutFail},
		{"in the selected subtest", "^TestX$/^case$", fatalOutput([]string{"TestX", "TestX/case"}, "pkg/a.TestX.func1(0x4ff15786c488?)"), OutFail},
		{"in a nested closure", "^TestX$", fatalOutput([]string{"TestX", "TestX/a/b"}, "pkg/a.TestX.func1.2(0x1?)"), OutFail},
		{"go 1.26 goroutine header", "^TestX$", strings.Replace(fatalOutput([]string{"TestX"}, "pkg/a.TestX(0x1?)"),
			"goroutine 36 gp=0x4ff1578025a0 m=0 mp=0x10306c700 [running]:", "goroutine 36 [running]:", 1), OutFail},
		{"in another subtest", "^TestX$/^case$", fatalOutput([]string{"TestX", "TestX/case2"}, "pkg/a.TestX.func2(0x1?)"), OutNotRun},
		{"in another test", "^TestX$", fatalOutput([]string{"TestXY"}, "pkg/a.TestXY(0x1?)"), OutNotRun},
		{"test of a similar name", "^TestX$", fatalOutput([]string{"TestX"}, "pkg/a.TestXY(0x1?)"), OutNotRun},
		{"on a goroutine the test started", "^TestX$", strings.Replace(fatalOutput([]string{"TestX"}, "pkg/a.TestX.func1()"),
			"testing.tRunner(0x4ff15786c488, 0x4ff15781a340)", "created by pkg/a.TestX in goroutine 35", 1), OutNotRun},
		{"before any test", "^TestX$", fatalOutput(nil, "pkg/a.TestX(0x1?)"), OutNotRun},
		{"no fatal error", "^TestX$", "=== RUN   TestX\nFAIL\tpkg/a\t0.1s\n", OutNotRun},
	} {
		if got := ClassifyRun(false, tc.out, tc.run); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
