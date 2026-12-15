package ai

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every "is this an abort" decision on an error that can come from caller code
// goes through IsCausedByAbort / abortCauseIs (bounded, cycle-safe). This test
// fails on a new unbounded errors.Is / errors.As with context.Canceled or
// context.DeadlineExceeded in the core area (pkg/ai, pkg/agent). The one
// accepted form is Context.Err() as the first argument: by the Context
// contract it is exactly context.Canceled or context.DeadlineExceeded, never an
// error of caller code.
func TestAbortDecisionsUseTheBoundedWalk(t *testing.T) {
	unbounded := regexp.MustCompile(`errors\.(Is|As)\(.*context\.(Canceled|DeadlineExceeded)`)
	ctxErr := regexp.MustCompile(`errors\.Is\([A-Za-z0-9_.]*(\.Err\(\)|Ctx\.Err\(\)),\s*context\.(Canceled|DeadlineExceeded)\)`)
	for _, dir := range []string{".", "../agent"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") || !unbounded.MatchString(line) {
					continue
				}
				if ctxErr.MatchString(line) {
					continue
				}
				t.Errorf("%s:%d: unbounded errors.Is/As on an abort sentinel; use IsCausedByAbort or abortCauseIs: %s", file, i+1, trimmed)
			}
		}
	}
}
