//go:build unix

package local

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// r116hold returns the path of a script that stands in for `sleep 30` in the
// group-kill cells: it execs a proctest waiter, so the process (same pid as
// the script) names a release directory of the test in its arguments and
// exits by itself at the end of the test. record notes a pid the cell read
// back; it is checked (never signalled) at the release (kill-audit-2 Q4).
func r116hold(t *testing.T) (hold string, record func(pid int)) {
	t.Helper()
	dir, record := proctest.Tree(t)
	hold = filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, []byte("#!/bin/sh\nexec "+proctest.Waiter(dir)+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return hold, record
}

// r116running reports whether a recorded pid is still the cell's process,
// from the process table only.
func r116running(t *testing.T, pid int) bool {
	t.Helper()
	return proctest.Running(t, pid)
}
