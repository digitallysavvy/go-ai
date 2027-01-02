package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// TS: packages/mcp/src/tool/mcp-stdio/create-child-process.test.ts :: createChildProcess > should spawn a child process
func TestTSPortCodexTailStdioBareSpawn(t *testing.T) {
	// process.execPath is Node in TS. Use an executable with no arguments
	// that exits by itself so cleanup only waits for our own child.
	executable := "true"
	if runtime.GOOS == "windows" {
		executable = "where.exe"
	}
	command, err := exec.LookPath(executable)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	transport := NewStdioTransport(StdioTransportConfig{Command: command})
	if err := transport.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := transport.proc.Reap(false); err != nil {
			var exit *exec.ExitError
			if runtime.GOOS != "windows" || !errors.As(err, &exit) {
				t.Error(err)
			}
		}
		if err := transport.stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
	})
	if transport.cmd.Process == nil || transport.cmd.Process.Pid <= 0 {
		t.Fatal("bare launch did not return a child PID")
	}
	if got := transport.cmd.Args; !reflect.DeepEqual(got, []string{command}) {
		t.Errorf("child args = %v, want the executable only", got)
	}
	if got := transport.cmd.Env; transport.env != nil || !reflect.DeepEqual(got, getEnvironment(nil)) {
		t.Error("child environment differs from default inheritance with no overrides")
	}
}
