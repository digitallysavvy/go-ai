//go:build tsportred

// FINDING (round 18): this port FAILS against product code. After a caller
// abort the agent settles the stream with the abort chunk before the fx turn
// body has cleared its turn state, so an immediate new prompt on the same
// session fails with "Continue the unfinished fx turn before prompting again."
// (the same test passes when the second prompt waits about 500ms). TS
// fx-session.ts clears state.turn in the failing turn before the agent sees it.
// Run with -tags tsportred.

package fx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// HarnessAgent-level port of the TS abort case, on the real core (wasm-gated:
// GOAI_FX_WASM_TEST=1). TS aborts through an AbortController with a reason;
// Go cancels the stream's context with a cause. TS reads `first.text`
// rejecting with the reason; Go reads the stream's Err, which carries the
// cause as text (an abort settles through the harness's abort chunk).
// TS: packages/harness-fx/src/fx-session-native.test.ts :: stable fx continuation > accepts a new prompt on the same session after a caller abort
func TestLibfxRealCoreAgentAcceptsNewPromptAfterAbort(t *testing.T) {
	gw := &gatewayServer{t: t}
	gw.respond = func(req *http.Request, _ string, _ int) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(readFixture(t, "gateway-1.sse.txt"))), Request: req}, nil
	}
	h := newRealHarness(t, gw, Settings{})
	a, err := harness.NewAgent(harness.AgentSettings{Harness: h, Model: "anthropic/claude-haiku-4-5", ActiveTools: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, harness.CreateSessionOptions{SandboxSession: newFakeSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Destroy(ctx) //nolint:errcheck
	reason := &abortReason{}
	turnCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	first, err := a.Stream(turnCtx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Reply READY.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	var terminal []provider.ChunkType
	stream := first.Stream()
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		if chunk.Type == provider.ChunkTypeText {
			cancel(reason)
		}
		if chunk.Type == provider.ChunkTypeError || chunk.Type == provider.ChunkTypeAbort {
			terminal = append(terminal, chunk.Type)
		}
	}
	if len(terminal) != 1 || terminal[0] != provider.ChunkTypeAbort {
		t.Errorf("error/abort chunks = %v, want [abort]", terminal)
	}
	if err := first.Err(); err == nil || (!errors.Is(err, reason) && !strings.Contains(err.Error(), reason.Error())) {
		t.Errorf("first turn error = %v, want the abort reason", err)
	}
	if session.HasUnfinishedTurn() {
		t.Error("aborted turn left an unfinished turn")
	}
	second, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Reply READY again.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	var retry []provider.ChunkType
	stream = second.Stream()
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		retry = append(retry, chunk.Type)
	}
	finished := false
	for _, ct := range retry {
		if ct == provider.ChunkTypeError || ct == provider.ChunkTypeAbort {
			t.Errorf("retry stream carried a %s chunk", ct)
		}
		if ct == provider.ChunkTypeFinish {
			finished = true
		}
	}
	if !finished {
		t.Errorf("retry stream has no finish chunk: %v", retry)
	}
	if err := second.Err(); err != nil {
		t.Errorf("retry error: %v", err)
	}
	if got := second.Text(); got != "READY" {
		t.Errorf("retry text = %q", got)
	}
	if n := gw.postCount(); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}
