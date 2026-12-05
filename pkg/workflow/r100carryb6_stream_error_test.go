package workflow

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS workflow-agent-stream-error.test.ts 'forwards the error part and resolves
// with its original value': the stream call does not fail, and the error part
// reaches the chunk stream with the original error value.
func TestR100carryb6StreamForwardsTheErrorPart(t *testing.T) {
	boom := errors.New("terminal model error")
	m := &fnModel{chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "t"},
		{Type: provider.ChunkTypeText, ID: "t", Text: "A partial answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "t"},
		{Type: provider.ChunkTypeError, Err: boom},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError},
	}}
	var mu sync.Mutex
	var errChunks []error
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt: "trigger the terminal error",
		OnChunk: func(c provider.StreamChunk) {
			if c.Type == provider.ChunkTypeError {
				mu.Lock()
				errChunks = append(errChunks, c.Err)
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("stream call failed: %v", err)
	}
	_ = st.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if len(errChunks) != 1 || !errors.Is(errChunks[0], boom) || st.FinishReason() != types.FinishReasonError {
		t.Fatalf("error chunks = %v, finish = %v, want the original error once and finish=error", errChunks, st.FinishReason())
	}
}

// TS 'reports an incomplete stream without output as a no-output error': the
// error says the stream ended without a finish
// chunk, and onError fires once with it.
func TestR100carryb6IncompleteStreamIsANoOutputError(t *testing.T) {
	m := &fnModel{chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1", ModelID: "mock-model"}},
	}}
	var mu sync.Mutex
	var errs []error
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt:  "trigger an incomplete stream",
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if st.Err() == nil || !strings.Contains(st.Err().Error(), "No output generated. The model stream ended without a finish chunk.") {
		t.Fatalf("err = %v", st.Err())
	}
	if len(errs) != 1 || errs[0] != st.Err() {
		t.Fatalf("onError calls = %v, want one with the stream error", errs)
	}
	// TS `lastStep?.finishReason ?? 'other'` (cr-r100-carry-b6-to-integrator).
	if st.FinishReason() != types.FinishReasonOther {
		t.Fatalf("finish reason = %v, want other", st.FinishReason())
	}
}
