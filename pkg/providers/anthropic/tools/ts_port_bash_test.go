package tools

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of packages/anthropic/src/tool/bash_20241022.test.ts and
// bash_20250124.test.ts. Go idiom: the AbortSignal is the call's context; the
// sandbox is a providerutils.SandboxSession whose Run records the context it
// received (the embedded nil interface covers the methods the case never calls).

type tsCtxKey struct{}

type tsRecordingSandbox struct {
	providerutils.SandboxSession
	gotCtx context.Context
	opts   providerutils.SandboxProcessOptions
}

func (s *tsRecordingSandbox) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.gotCtx, s.opts = ctx, opts
	return providerutils.SandboxRunResult{ExitCode: 0}, nil
}

func tsBashPassesContext(t *testing.T, tool types.Tool) {
	t.Helper()
	ctx := context.WithValue(context.Background(), tsCtxKey{}, "abort-signal")
	sb := &tsRecordingSandbox{}
	if _, err := tool.Execute(ctx, map[string]interface{}{"command": "ls"}, types.ToolExecutionOptions{ToolCallID: "tool-call-id", ExperimentalSandbox: sb}); err != nil {
		t.Fatal(err)
	}
	if sb.gotCtx == nil || sb.gotCtx.Value(tsCtxKey{}) != "abort-signal" {
		t.Fatal("the sandbox did not receive the caller's context (abort signal)")
	}
	if sb.opts.Command != "ls" {
		t.Errorf("command = %q", sb.opts.Command)
	}
}

// TS: packages/anthropic/src/tool/bash_20241022.test.ts :: bash_20241022 tool > passes abort signal to sandbox command execution
func TestTSPortBash20241022PassesAbortSignal(t *testing.T) { tsBashPassesContext(t, Bash20241022()) }

// TS: packages/anthropic/src/tool/bash_20250124.test.ts :: bash_20250124 tool > passes abort signal to sandbox command execution
func TestTSPortBash20250124PassesAbortSignal(t *testing.T) { tsBashPassesContext(t, Bash20250124()) }
