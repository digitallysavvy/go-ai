package harness

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// heldDoneControl is a prompt control whose Done closes only after release, so
// the driver cannot see the adapter's stream end on its own.
type heldDoneControl struct {
	PromptControl
	release chan struct{}
}

func (c heldDoneControl) Done() <-chan struct{} { return c.release }

// A cancellation that comes after the adapter emitted the turn's terminal
// finish leaves the finished turn finished: the stream ends with the finish,
// not an abort, and the result has no error. TS reads the abort only as a part
// that follows the finish on the harness stream. The driver used to select
// between the adapter's parts and the caller's ctx: with the finish read and
// the control still open it settled the turn as an abort every time, and with
// the finish queued it picked one of the two at random
// (TestLibfxRealCoreAgentAcceptsNewPromptAfterAbort on CI). The adapter's
// control stays open until the stream was read, so the driver waits on the
// cancellation alone, whether or not it already read the finish.
func TestRunPromptCancelAfterTheAdapterFinishedKeepsTheFinish(t *testing.T) {
	emitted := make(chan struct{})
	mock := newScriptedHarness(func(emit func(StreamPart)) {
		emit(&StreamStartPart{})
		emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
		emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
		close(emitted)
	}, nil)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseControl := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseControl()
	ms := mock.session.(*mockSession)
	inner := ms.doPromptTurn
	ms.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
		c, err := inner(ctx, o)
		if err != nil {
			return nil, err
		}
		return heldDoneControl{PromptControl: c, release: release}, nil
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	out := runPrompt(ctx, runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	testwait.Wait(t, emitted)
	cancel(errors.New("stop after the finish"))

	var types []provider.ChunkType
	stream := out.Result.Stream()
	for {
		chunk, err := stream.Next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("stream error: %v", err)
			}
			break
		}
		types = append(types, chunk.Type)
	}
	releaseControl()
	testwait.Wait(t, out.Done)
	if n := len(types); n == 0 || types[n-1] != provider.ChunkTypeFinish {
		t.Fatalf("chunks = %v, want them to end with the adapter's finish", types)
	}
	for _, ct := range types {
		if ct == provider.ChunkTypeAbort || ct == provider.ChunkTypeError {
			t.Fatalf("chunks = %v: a %s after the adapter finished", types, ct)
		}
	}
	if err := out.Result.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}

// The same with the parts queued and the caller's ctx already done before the
// driver reads anything: the adapter emits the whole turn and the caller
// cancels inside DoPromptTurn, which runs on the driver goroutine before its
// read loop starts. Every read then finds a part and the cancellation ready
// at once; the parts were emitted first, so they win, and the turn finishes.
func TestRunPromptPartsQueuedBeforeTheCancelAreReadFirst(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	mock := newScriptedHarness(func(func(StreamPart)) {}, nil)
	release := make(chan struct{})
	defer close(release)
	ms := mock.session.(*mockSession)
	inner := ms.doPromptTurn
	ms.doPromptTurn = func(c context.Context, o PromptTurnOptions) (PromptControl, error) {
		ctl, err := inner(c, o)
		if err != nil {
			return nil, err
		}
		o.Emit(&StreamStartPart{})
		o.Emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
		o.Emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
		cancel(errors.New("cancelled after the adapter emitted the turn"))
		return heldDoneControl{PromptControl: ctl, release: release}, nil
	}
	out := runPrompt(ctx, runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	var types []provider.ChunkType
	stream := out.Result.Stream()
	for {
		chunk, err := stream.Next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("stream error: %v after %v", err, types)
			}
			break
		}
		types = append(types, chunk.Type)
	}
	if n := len(types); n == 0 || types[n-1] != provider.ChunkTypeFinish {
		t.Fatalf("chunks = %v, want them to end with the adapter's finish", types)
	}
	if err := out.Result.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}
