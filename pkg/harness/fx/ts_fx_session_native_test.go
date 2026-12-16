// Round 19: this port was red in round 18 (F1). After a caller abort the agent
// settles the stream with the abort chunk before the fx turn body has cleared
// its turn state; runTurn now waits for an aborted turn to settle (bounded by
// the new prompt's ctx), so an immediate new prompt succeeds. Needs
// GOAI_FX_WASM_TEST=1.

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
	gw.respond = func(req *http.Request, _ string, index int) (*http.Response, error) {
		fixture := readFixture(t, "gateway-1.sse.txt")
		if index > 0 {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixture)), Request: req}, nil
		}
		// The first turn's model stream stops after its text delta until the
		// abort cancels the request: the caller cancels on the text chunk,
		// so the turn cannot end before the cancel (TS gets that order from
		// its event loop; a Go turn could otherwise run to its finish before
		// the consumer read the text chunk).
		cut := strings.Index(fixture, `data: {"type":"text-end"`)
		if cut < 0 {
			t.Fatal("fixture has no text-end event")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: &heldSSEBody{head: strings.NewReader(fixture[:cut]), ctx: req.Context()}, Request: req}, nil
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

// heldSSEBody serves head and then blocks until ctx (the request's) ends.
type heldSSEBody struct {
	head *strings.Reader
	ctx  context.Context
}

func (b *heldSSEBody) Read(p []byte) (int, error) {
	if b.head.Len() > 0 {
		return b.head.Read(p)
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *heldSSEBody) Close() error { return nil }
