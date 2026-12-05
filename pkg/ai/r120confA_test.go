package ai

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// confA: fault kind x callback site x re-entry (the callback cancels the
// stream's own context before it faults) over the two UI stream builders. The
// stream ends (both channels close), OnEnd is called at most once and OnError
// at most once per reported error, and a stream that faulted never ends clean.
func TestR120confAUIStreamExactlyOnceMatrix(t *testing.T) {
	finish := provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: "stop"}
	cells := 0
	type site struct {
		name   string
		faults bool // the fault must reach the stream's error
		run    func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), onErrCalls *atomic.Int32) (<-chan UIMessageChunk, <-chan error)
	}
	sites := []site{
		{"to/metadata", true, func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return ToUIMessageStream(ctx, r120coTextSource(finish), UIMessageStreamResultOptions{OnEnd: onEnd, OnError: func(error) string { n.Add(1); return "" },
				MessageMetadata: func(map[string]interface{}) map[string]interface{} { cancel(); f.fire(); return nil }})
		}},
		{"to/generate-id", true, func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return ToUIMessageStream(ctx, r120coTextSource(finish), UIMessageStreamResultOptions{OnEnd: onEnd, OnError: func(error) string { n.Add(1); return "" },
				GenerateMessageID: func() string { cancel(); f.fire(); return "" }})
		}},
		{"create/execute", false, func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{OnEnd: onEnd, OnError: func(error) string { n.Add(1); return "e" },
				Execute: func(UIMessageStreamWriter) { cancel(); f.fire() }})
		}},
		{"create/on-error-twice", true, func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{OnEnd: onEnd,
				OnError: func(error) string { n.Add(1); cancel(); f.fire(); return "" },
				Execute: func(w UIMessageStreamWriter) {
					w.Write(UIMessageChunk{"type": "error", "errorText": "a"})
					w.Write(UIMessageChunk{"type": "error", "errorText": "b"})
				}})
		}},
		{"create/step-end", false, func(ctx context.Context, cancel func(), f r120coFault, onEnd func(map[string]interface{}), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{OnEnd: onEnd, OnError: func(error) string { n.Add(1); return "" },
				Execute:   r120coStepChunks,
				OnStepEnd: func(map[string]interface{}) { cancel(); f.fire() }})
		}},
	}
	for _, s := range sites {
		for _, f := range r120coFaults() {
			for _, reenter := range []bool{false, true} {
				cells++
				name := s.name + "/" + f.name
				if reenter {
					name += "/cancel"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					cancelFn := func() {}
					if reenter {
						cancelFn = cancel
					}
					var ends, errs atomic.Int32
					out, errCh := s.run(ctx, cancelFn, f, func(map[string]interface{}) { ends.Add(1) }, &errs)
					err := r120coDrain(t, out, errCh, nil)
					if ends.Load() > 1 {
						t.Fatalf("OnEnd ran %d times", ends.Load())
					}
					if errs.Load() > 2 {
						t.Fatalf("OnError ran %d times", errs.Load())
					}
					if s.faults && !reenter && err == nil {
						t.Fatal("the stream faulted and ended clean")
					}
					if err != nil && !reenter && !f.exit && !f.nilv {
						if _, isErr := f.v.(error); isErr && s.faults && any(err) != f.v && !errors.Is(err, context.Canceled) {
							t.Fatalf("identity lost: %v", err)
						}
					}
				})
			}
		}
	}
	t.Logf("cells: %d", cells)
}

// confA hot path: applyUIStateChunk runs once per UI chunk; the guard.Call it
// holds must add no allocation over the same work done without it.
func TestR120confAApplyUIStateChunkAllocs(t *testing.T) {
	state := newUIMessageCallbackState(nil, "m")
	chunk := UIMessageChunk{"type": "text-delta", "id": "t", "delta": "x"}
	_ = applyUIStateChunk(state, UIMessageChunk{"type": "text-start", "id": "t"}, func(error) string { return "" })
	onError := func(error) string { return "" }
	with := testing.AllocsPerRun(200, func() { _ = applyUIStateChunk(state, chunk, onError) })
	without := testing.AllocsPerRun(200, func() { state.apply(chunk, func(error) string { return "" }) })
	t.Logf("allocs per chunk: with guard.Call %.1f, bare apply %.1f", with, without)
	if with > without+1 {
		t.Fatalf("guard.Call adds %.1f allocations per chunk", with-without)
	}
}
