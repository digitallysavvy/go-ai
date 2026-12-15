//go:build unix

package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// The re-executed children of the stdio lifecycle tests never get a signal
// from the test itself (kill-audit-2 Q4): the transport under test is what
// stops them. Each child carries "mcptest-dir=<dir>" in its arguments and,
// where it used to sleep, waits for <dir>/release instead (mcpTestHold). The
// test's cleanup (proctest.Tree) creates the release file, waits for the
// children to leave and reports the ones that do not, leaving them running. Whether a pid is
// still one of the test's processes is decided from the process table (the
// state and the command line naming the directory), never by signalling it.

const mcpTestDirArg = "mcptest-dir="

// mcpTestDir is the directory of the running child, "" in the test process.
func mcpTestDir() string {
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, mcpTestDirArg) {
			return strings.TrimPrefix(a, mcpTestDirArg)
		}
	}
	return ""
}

// mcpTestHold is a child's long wait: it returns once the release file of
// its directory exists, or wake is closed, at most ten minutes.
func mcpTestHold(wake <-chan os.Signal) {
	release := filepath.Join(mcpTestDir(), "release")
	end := time.Now().Add(10 * time.Minute)
	for time.Now().Before(end) {
		if _, err := os.Stat(release); err == nil && mcpTestDir() != "" {
			return
		}
		select {
		case <-wake:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// mcpTestTree is proctest.Tree: the directory of one child tree, released at
// the end of the test.
func mcpTestTree(t *testing.T) (dir string, record func(pid int)) {
	t.Helper()
	return proctest.Tree(t)
}

// mcpTestRunning reports whether a recorded pid is still the test's process.
func mcpTestRunning(t *testing.T, pid int) bool {
	t.Helper()
	return proctest.Running(t, pid)
}
