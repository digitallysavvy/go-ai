//go:build unix

package mcp

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// Contract (P1 / P3): Close of a stdio transport ends the child's whole process
// group (also a grandchild blocked opening a FIFO or ignoring SIGTERM) and
// returns promptly, also when a process that left the group (setsid) holds the
// stderr pipe. A child that exits by itself has what it left in its group
// killed (the exit watcher), the group of a daemon that left it is out of reach.
func TestR120StdioCloseStopsTheWholeGroup(t *testing.T) {
	for _, sh := range proctest.Shapes() {
		t.Run(sh.Name, func(t *testing.T) {
			dir := t.TempDir()
			proctest.Cleanup(t, dir)
			tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", sh.Script(dir)}, Stderr: io.Discard})
			if err := tr.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			sh.WaitStarted(t, dir)
			closed := make(chan struct{})
			go func() { _ = tr.Close(); close(closed) }()
			select {
			case <-closed:
			case <-time.After(15 * time.Second):
				t.Fatal("Close did not return")
			}
			sh.Expect(t, dir)
		})
	}
}
