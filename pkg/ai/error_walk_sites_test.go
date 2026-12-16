package ai

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The SDK applies steps to every error of a generate, stream or agent call
// (retry classification, gateway wrapping, OnError / OnStepError events,
// telemetry redaction, error-to-UI-chunk conversion, tool error handling). The
// error can come from caller code and its Unwrap chain can be cyclic, which
// ends neither errors.Is, errors.As nor an errors.Unwrap loop (a joined cycle
// overflows the stack). The core area therefore reads error chains only through
// pkg/internal/errwalk. This test fails on a new errors.Is / errors.As /
// errors.Unwrap in the non-test files of pkg/ai, pkg/agent, pkg/telemetry,
// pkg/workflow, pkg/middleware, pkg/jsonparser, pkg/provider/errors and pkg/internal/retry. The one accepted form is
// Context.Err() as the first argument of errors.Is (exactly context.Canceled or
// context.DeadlineExceeded by the Context contract, never an error of caller
// code).
var (
	errorWalkUnbounded = regexp.MustCompile(`\berrors\.(Is|As|Unwrap)\(`)
	errorWalkCtxErr    = regexp.MustCompile(`errors\.Is\([A-Za-z0-9_.]*(\.Err\(\)|Ctx\.Err\(\)),\s*context\.(Canceled|DeadlineExceeded)\)`)
)

// errorWalkUnboundedLines returns the 1-based lines of src that use an
// unbounded error walk.
func errorWalkUnboundedLines(src string) []int {
	var out []int
	for i, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		if errorWalkUnbounded.MatchString(errorWalkCtxErr.ReplaceAllString(line, "")) {
			out = append(out, i+1)
		}
	}
	return out
}

func TestErrorWalkSitesUseTheBoundedWalk(t *testing.T) {
	for _, dir := range []string{".", "../agent", "../telemetry", "../workflow", "../middleware", "../jsonparser", "../internal/retry", "../provider/errors"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no files in %s", dir)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(data), "\n")
			for _, n := range errorWalkUnboundedLines(string(data)) {
				t.Errorf("%s:%d: unbounded errors.Is/As/Unwrap on an error that can come from caller code; use pkg/internal/errwalk: %s", file, n, strings.TrimSpace(lines[n-1]))
			}
		}
	}
}

// The detector itself: the spellings it must catch and the ones it must not.
func TestErrorWalkSitesDetector(t *testing.T) {
	cases := []struct {
		line string
		bad  bool
	}{
		{`if errors.Is(err, io.EOF) {`, true},
		{`if errors.As(err, &target) {`, true},
		{`for e := err; e != nil; e = errors.Unwrap(e) {`, true},
		{`x := errors.Is(err, context.Canceled) || ok`, true},
		{`if errors.Is(execCtx.Err(), context.DeadlineExceeded) {`, false},
		{`if errors.Is(execCtx.Err(), context.DeadlineExceeded) || errors.Is(err, io.EOF) {`, true},
		{`// errors.Is(err, context.Canceled) in a comment`, false},
		{`if errwalk.Is(err, io.EOF) {`, false},
		{`errors.New("x")`, false},
	}
	for _, tc := range cases {
		if got := len(errorWalkUnboundedLines(tc.line)) == 1; got != tc.bad {
			t.Errorf("%q: flagged = %v, want %v", tc.line, got, tc.bad)
		}
	}
}
