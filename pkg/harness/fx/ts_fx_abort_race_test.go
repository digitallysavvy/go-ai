package fx

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A caller that cancels after the adapter emitted the turn's terminal finish
// gets that finish, not an abort: TS reads the abort only as a part that
// follows the finish on the harness stream. The driver used to select between
// the adapter's parts and the caller's ctx, so the outcome was random once
// both were ready (TestLibfxRealCoreAgentAcceptsNewPromptAfterAbort failed on
// CI with "error/abort chunks = [], want [abort]" when the whole fixture was
// answered before the consumer read the text chunk; the same window also gave
// an abort after a finish). Here the consumer is held at the text chunk until
// the adapter's Emit of finish returned, and the adapter's control stays open
// until the stream was read, so the driver waits on the cancellation alone.
// Real core: GOAI_FX_WASM_TEST=1 (skips when the wasm is absent).
func TestLibfxRealCoreCancelAfterTheAdapterFinishedKeepsTheFinish(t *testing.T) {
	gw := &gatewayServer{t: t}
	gw.respond = func(req *http.Request, _ string, _ int) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(readFixture(t, "gateway-1.sse.txt"))), Request: req}, nil
	}
	finished, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseControl := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseControl()
	h := &finishHookHarness{libfxHarness: newRealHarness(t, gw, Settings{}), finished: finished, release: release}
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
	turnCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	first, err := a.Stream(turnCtx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Reply READY.", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	var types []provider.ChunkType
	stream := first.Stream()
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		types = append(types, chunk.Type)
		if chunk.Type == provider.ChunkTypeText {
			testwait.Wait(t, finished)
			cancel(&abortReason{})
		}
	}
	releaseControl()
	if n := len(types); n == 0 || types[n-1] != provider.ChunkTypeFinish {
		t.Errorf("chunks = %v, want them to end with the adapter's finish", types)
	}
	for _, ct := range types {
		if ct == provider.ChunkTypeError || ct == provider.ChunkTypeAbort {
			t.Errorf("chunks = %v: a %s after the adapter finished", types, ct)
		}
	}
	if err := first.Err(); err != nil {
		t.Errorf("first turn error = %v, want nil (the turn finished before the cancel)", err)
	}
	if got := first.Text(); got != "READY" {
		t.Errorf("text = %q", got)
	}
}

// finishHookHarness is the real libfx harness whose sessions close finished
// once the adapter's Emit of the turn's terminal finish part returned, and
// whose prompt controls report Done only after release.
type finishHookHarness struct {
	*libfxHarness
	finished, release chan struct{}
}

func (h *finishHookHarness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	s, err := h.libfxHarness.DoStart(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &finishHookSession{libfxSession: s.(*libfxSession), finished: h.finished, release: h.release}, nil
}

type finishHookSession struct {
	*libfxSession
	finished, release chan struct{}
	once              sync.Once
}

func (s *finishHookSession) DoPromptTurn(ctx context.Context, opts harness.PromptTurnOptions) (harness.PromptControl, error) {
	emit := opts.Emit
	opts.Emit = func(part harness.StreamPart) {
		emit(part)
		if part.PartType() == harness.PartTypeFinish {
			s.once.Do(func() { close(s.finished) })
		}
	}
	c, err := s.libfxSession.DoPromptTurn(ctx, opts)
	if err != nil {
		return nil, err
	}
	held := &heldControl{PromptControl: c, done: make(chan struct{})}
	go func() {
		<-c.Done()
		<-s.release
		close(held.done)
	}()
	return held, nil
}

// heldControl is a prompt control whose Done closes only after the test
// released it.
type heldControl struct {
	harness.PromptControl
	done chan struct{}
}

func (c *heldControl) Done() <-chan struct{} { return c.done }
