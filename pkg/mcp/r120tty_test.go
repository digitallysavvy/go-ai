//go:build unix

package mcp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// Contract (terminal): a stdio server has no controlling terminal; /dev/tty
// fails at once, and Close ends the server.
func TestR120MCPStdioServerHasNoControllingTerminal(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
		out := filepath.Join(t.TempDir(), "out")
		tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", "{ " + script + "\n} > " + out + "; sleep 300"}, Stderr: io.Discard})
		if err := tr.Connect(ctx); err != nil {
			return "", err
		}
		defer func() { _ = tr.Close() }()
		for ctx.Err() == nil {
			if b, err := os.ReadFile(out); err == nil && strings.HasSuffix(string(b), "\n") {
				return string(b), nil
			}
			time.Sleep(10 * time.Millisecond)
		}
		return "", ctx.Err()
	})
}
