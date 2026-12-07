package ai

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TestSmoothStream_EmitsIncrementallyViaEmitter verifies that, when an
// emitter is installed in ctx (as StreamText's processStream now does around
// every ExperimentalTransform call), SmoothStream sends each detected match
// through the emitter immediately rather than batching all of a single
// input delta's matches into its return value.
func TestSmoothStream_EmitsIncrementallyViaEmitter(t *testing.T) {
	t.Parallel()

	var delayCalls int
	fn, err := SmoothStream(SmoothStreamOptions{
		internalDelay: func(context.Context, *int) { delayCalls++ },
	})
	if err != nil {
		t.Fatalf("SmoothStream() error = %v", err)
	}

	var emitted []provider.StreamChunk
	emit := func(c provider.StreamChunk) { emitted = append(emitted, c) }
	ctx := WithStreamTransformEmitter(context.Background(), emit)

	returned := fn(ctx, textChunk("1", "one two three "))

	if len(returned) != 0 {
		t.Fatalf("expected nothing in the return value when an emitter is installed, got %+v", returned)
	}
	if len(emitted) != 3 {
		t.Fatalf("expected 3 emitted word chunks, got %d: %+v", len(emitted), emitted)
	}
	var gotTexts []string
	for _, c := range emitted {
		gotTexts = append(gotTexts, c.Text)
	}
	want := []string{"one ", "two ", "three "}
	for i, w := range want {
		if gotTexts[i] != w {
			t.Fatalf("emitted[%d] = %q, want %q (all: %v)", i, gotTexts[i], w, gotTexts)
		}
	}
	// One delay between each pair of matches (and after the last, matching
	// the pre-existing batch-mode behavior/test expectations).
	if delayCalls != 3 {
		t.Fatalf("delay calls = %d, want 3", delayCalls)
	}
}

// TestStreamText_SmoothStreamDeliversChunksIncrementally is an end-to-end
// test: StreamText with SmoothStream as an ExperimentalTransform should
// deliver OnChunk callbacks spaced apart in real time by (approximately) the
// configured delay, rather than delivering every smoothed chunk from a
// single provider delta all at once. This is the behavior the emitter hook
// exists for — see WithStreamTransformEmitter / StreamTransformEmitterFromContext.
func TestStreamText_SmoothStreamDeliversChunksIncrementally(t *testing.T) {
	t.Parallel()

	// The delay hook records into the same log as OnChunk, so the order of the
	// two shows incremental delivery without measuring time: a batched
	// transform would log all the delays before the first chunk.
	var mu sync.Mutex
	var log []string
	transform, err := SmoothStream(SmoothStreamOptions{
		internalDelay: func(context.Context, *int) {
			mu.Lock()
			log = append(log, "delay")
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("SmoothStream() error = %v", err)
	}

	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				// A single large delta: word-chunking splits it into 4 words.
				{Type: provider.ChunkTypeText, Text: "one two three four "},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}

	ended := make(chan struct{})
	_, err = StreamText(context.Background(), StreamTextOptions{
		Model:                 model,
		Prompt:                "hi",
		ExperimentalTransform: []StreamTransformFunc{transform},
		OnChunk: func(c provider.StreamChunk) {
			if c.Type != provider.ChunkTypeText {
				return
			}
			mu.Lock()
			log = append(log, "chunk")
			mu.Unlock()
		},
		OnEnd: func(*StreamTextResult) { close(ended) },
	})
	if err != nil {
		t.Fatalf("StreamText() error = %v", err)
	}
	select {
	case <-ended:
	case <-time.After(30 * time.Second): // hang net
		t.Fatal("the run did not end")
	}

	mu.Lock()
	defer mu.Unlock()
	if got, want := strings.Join(log, " "), strings.Repeat("chunk delay ", 4); got+" " != want {
		t.Fatalf("order = %q, want each chunk delivered before the next delay (%q)", got, want)
	}
}

// TestStreamText_TransformChainAppliesEarlyEmittedChunksToLaterTransforms
// verifies that a chunk an earlier transform emits via the installed emitter
// (rather than returning it) still passes through every later transform in
// opts.ExperimentalTransform, matching TS pipeThrough chaining every
// TransformStream's output into the next stage (hand-off: "transform
// chaining"). Without chaining, an early-emitted chunk from transform 1
// would skip transform 2 and reach OnChunk unmodified.
func TestStreamText_TransformChainAppliesEarlyEmittedChunksToLaterTransforms(t *testing.T) {
	t.Parallel()

	// transform1 emits every text chunk immediately via the emitter (like
	// SmoothStream) instead of returning it.
	transform1 := func(ctx context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type != provider.ChunkTypeText {
			return []provider.StreamChunk{c}
		}
		if emit, ok := StreamTransformEmitterFromContext(ctx); ok {
			emit(c)
			return nil
		}
		return []provider.StreamChunk{c}
	}
	// transform2 uppercases text chunks. It must see transform1's
	// emitter-delivered chunks, not just chunks that reach it via return
	// values.
	transform2 := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeText {
			c.Text = strings.ToUpper(c.Text)
		}
		return []provider.StreamChunk{c}
	}

	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "hi"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}

	var mu sync.Mutex
	var texts []string
	done := make(chan struct{})
	_, err := StreamText(context.Background(), StreamTextOptions{
		Model:                 model,
		Prompt:                "hi",
		ExperimentalTransform: []StreamTransformFunc{transform1, transform2},
		OnChunk: func(c provider.StreamChunk) {
			if c.Type != provider.ChunkTypeText {
				return
			}
			mu.Lock()
			texts = append(texts, c.Text)
			mu.Unlock()
		},
		OnEnd: func(*StreamTextResult) { close(done) },
	})
	if err != nil {
		t.Fatalf("StreamText() error = %v", err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for OnEnd")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(texts) != 1 || texts[0] != "HI" {
		t.Fatalf("texts = %v, want [\"HI\"] (transform1's emitted chunk must reach transform2)", texts)
	}
}
