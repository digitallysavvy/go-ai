package ai

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r114waitPipeParked returns once a pipe goroutine is parked in the demand
// wait (the output has no reader, so the part the provider returned is held
// back). The scheduler state is observed, not guessed; 30 s is a hang net.
func r114waitPipeParked(t *testing.T, d *streamDemand) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for d.waiting.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the pipe never parked in the demand wait")
		}
		runtime.Gosched()
	}
}

// r114waitAudioCancelled waits for the pipe's failure path to cancel the
// caller's audio stream (it runs after the result promises are rejected).
func r114waitAudioCancelled(t *testing.T, audio *mockChanAudioStream) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second) // hang net
	for {
		if cancelled, _ := audio.wasCancelled(); cancelled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("expected the audio stream to be cancelled after the mid-send cancellation")
		}
		runtime.Gosched()
	}
}

// TS finishReason on the `finish` part is optional (`finishReason?`) and an
// undefined value is not serialized: a finish part without a reason (TS
// WorkflowAgent closeOutput writes `{type: 'finish'}`) is `{"type":"finish"}`,
// never `"finishReason":""` (not a member of the chunk schema's enum), on every
// path that writes it.
func TestR114revwfFinishWithoutReasonOmitsTheKey(t *testing.T) {
	wire := func(chunks []provider.StreamChunk) string {
		ch, errc := ToUIMessageStream(context.Background(), testutil.NewMockTextStream(chunks))
		var out []string
		for c := range ch {
			b, _ := json.Marshal(map[string]interface{}(c))
			out = append(out, string(b))
		}
		<-errc
		return strings.Join(out, " ")
	}
	// StreamText-shaped parts (one to one).
	if got := wire([]provider.StreamChunk{{Type: provider.ChunkTypeStart}, {Type: provider.ChunkTypeStartStep}, {Type: provider.ChunkTypeFinishStep}, {Type: provider.ChunkTypeFinish}}); !strings.HasSuffix(got, `{"type":"finish-step"} {"type":"finish"}`) {
		t.Fatalf("one-to-one wire = %s", got)
	}
	// A raw provider stream whose finish part has no reason.
	if got := wire([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "x"}, {Type: provider.ChunkTypeFinish}}); !strings.HasSuffix(got, `{"type":"finish"}`) || strings.Contains(got, "finishReason") {
		t.Fatalf("raw wire = %s", got)
	}
	// A reason that is there is written.
	if got := wire([]provider.StreamChunk{{Type: provider.ChunkTypeStart}, {Type: provider.ChunkTypeStartStep}, {Type: provider.ChunkTypeFinishStep}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}); !strings.HasSuffix(got, `{"finishReason":"stop","type":"finish"}`) {
		t.Fatalf("wire with a reason = %s", got)
	}
	// The single-part form.
	c, ok := ToUIMessageChunk(provider.StreamChunk{Type: provider.ChunkTypeFinish}, UIMessageStreamResultOptions{})
	if b, _ := json.Marshal(map[string]interface{}(c)); !ok || string(b) != `{"type":"finish"}` {
		t.Fatalf("ToUIMessageChunk = %s, %v", b, ok)
	}
}
