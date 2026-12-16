package openai

import (
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Go twins of the throwIfOpenAIStreamErrorBeforeOutput cases in
// packages/openai/src/openai-stream-error.test.ts. TS wraps a parsed chunk
// stream and resolves a promise; Go's responsesStream is pulled with Next, so
// "the call fails" is the first Next returning the provider error and "the
// stream is handed out" is Next returning chunks. The abstract TS chunks map
// to Responses events: created = response.created, accepted =
// response.in_progress, output = response.output_item.added, error = an
// "error" frame. A stall is simulated by a writer that pauses longer than the
// 50ms accepted-grace window; the pause is the input, not a synchronisation.

const (
	tsseCreated  = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"created_at\":1,\"model\":\"m\"}}\n\n"
	tsseAccepted = "data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"r\",\"created_at\":1,\"model\":\"m\"}}\n\n"
	tsseOutput   = "data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[]}}\n\n"
	tsseStall    = 150 * time.Millisecond
	tsseWatchdog = 30 * time.Second
)

func tsseError(message string) string {
	return "data: {\"type\":\"error\",\"sequence_number\":3,\"code\":\"server_error\",\"message\":\"" + message + "\",\"param\":null}\n\n"
}

// tsseSource is the source stream: it records Close calls (TS cancel).
type tsseSource struct {
	*io.PipeReader
	closed atomic.Int32
}

func (s *tsseSource) Close() error {
	s.closed.Add(1)
	return s.PipeReader.Close()
}

type tsseResult struct {
	chunks []*provider.StreamChunk
	err    error
}

// tsseRun feeds the frames produced by feed to a new responsesStream (raw
// chunks on) and drains it, under a watchdog.
func tsseRun(t *testing.T, feed func(pw *io.PipeWriter)) (*tsseSource, tsseResult) {
	t.Helper()
	pr, pw := io.Pipe()
	src := &tsseSource{PipeReader: pr}
	go func() {
		feed(pw)
	}()
	done := make(chan tsseResult, 1)
	go func() {
		s := newResponsesStream(src, true)
		var res tsseResult
		for {
			c, err := s.Next()
			if err != nil {
				if err != io.EOF {
					res.err = err
				}
				break
			}
			res.chunks = append(res.chunks, c)
		}
		done <- res
	}()
	select {
	case res := <-done:
		return src, res
	case <-time.After(tsseWatchdog):
		_ = pw0(src)
		t.Fatal("watchdog: stream did not finish")
		return nil, tsseResult{}
	}
}

func pw0(s *tsseSource) error { return s.PipeReader.CloseWithError(errors.New("watchdog")) }

func tsseWrite(pw *io.PipeWriter, frames ...string) {
	for _, f := range frames {
		if _, err := pw.Write([]byte(f)); err != nil {
			return
		}
	}
}

func tsseRawPayloads(chunks []*provider.StreamChunk) []string {
	var out []string
	for _, c := range chunks {
		if c.Type != provider.ChunkTypeRaw {
			continue
		}
		raw, _ := c.Raw.(map[string]interface{})
		if typ, ok := raw["type"].(string); ok {
			out = append(out, typ)
		}
	}
	return out
}

func tsseWantProviderError(t *testing.T, res tsseResult, bodyPart string) {
	t.Helper()
	if len(res.chunks) != 0 {
		t.Fatalf("chunks delivered before the failure: %d", len(res.chunks))
	}
	var pe *providererrors.ProviderError
	if !errors.As(res.err, &pe) || !strings.Contains(pe.ResponseBody, bodyPart) {
		t.Fatalf("err = %v (%T), want a ProviderError whose body contains %q", res.err, res.err, bodyPart)
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > should throw when an error frame arrives before output without cancelling the source
func TestTSPortStreamErrorThrowsBeforeOutputWithoutCancellingSource(t *testing.T) {
	src, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseError("quota exceeded"))
		// output after the error is ignored; the source is not cancelled.
		tsseWrite(pw, tsseOutput)
		_ = pw.Close()
	})
	tsseWantProviderError(t, res, "quota exceeded")
	if n := src.closed.Load(); n != 0 {
		t.Fatalf("source closed %d times, want 0 (no cancel)", n)
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > should resolve on the first output chunk and replay all chunks to the consumer
func TestTSPortStreamErrorResolvesOnFirstOutputAndReplaysAllChunks(t *testing.T) {
	_, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseOutput)
		_ = pw.Close()
	})
	if res.err != nil {
		t.Fatal(res.err)
	}
	got := tsseRawPayloads(res.chunks)
	want := []string{"response.created", "response.output_item.added"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("raw chunks = %v, want %v", got, want)
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > should keep blocking until output when no accepted-chunk detector is provided
func TestTSPortStreamErrorKeepsBlockingUntilOutputWithoutAcceptedChunk(t *testing.T) {
	// Without response.in_progress (the accepted chunk) no grace is armed:
	// an error frame after a stall longer than the grace window still fails
	// the call, and output after the stall is replayed with the earlier chunks.
	_, failed := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated)
		time.Sleep(tsseStall)
		tsseWrite(pw, tsseError("late failure"))
		_ = pw.Close()
	})
	tsseWantProviderError(t, failed, "late failure")

	_, ok := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated)
		time.Sleep(tsseStall)
		tsseWrite(pw, tsseOutput)
		_ = pw.Close()
	})
	if ok.err != nil {
		t.Fatal(ok.err)
	}
	if got := strings.Join(tsseRawPayloads(ok.chunks), ","); got != "response.created,response.output_item.added" {
		t.Fatalf("raw chunks = %v", got)
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > with an accepted-chunk detector > should resolve after the grace window when the stream stalls after acceptance
func TestTSPortStreamErrorResolvesAfterGraceWhenStreamStallsAfterAcceptance(t *testing.T) {
	// After the stall the stream is handed out, so an error frame is an error
	// part (not a failed call) and a chunk that arrives later still reaches
	// the consumer.
	_, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseAccepted)
		time.Sleep(tsseStall)
		tsseWrite(pw, tsseOutput)
		_ = pw.Close()
	})
	if res.err != nil {
		t.Fatal(res.err)
	}
	if got := strings.Join(tsseRawPayloads(res.chunks), ","); got != "response.created,response.in_progress,response.output_item.added" {
		t.Fatalf("raw chunks = %v", got)
	}
	_, errPart := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseAccepted)
		time.Sleep(tsseStall)
		tsseWrite(pw, tsseError("after grace"))
		_ = pw.Close()
	})
	if errPart.err != nil {
		t.Fatalf("an error frame after the grace window failed the call: %v", errPart.err)
	}
	var sawErrorPart bool
	for _, c := range errPart.chunks {
		if c.Type == provider.ChunkTypeError {
			sawErrorPart = true
		}
	}
	if !sawErrorPart {
		t.Fatal("no error part delivered")
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > with an accepted-chunk detector > should still throw when an error frame is flushed together with the accepted chunk
func TestTSPortStreamErrorStillThrowsWhenErrorFlushedWithAcceptedChunk(t *testing.T) {
	_, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseAccepted, tsseError("insufficient quota"))
		_ = pw.Close()
	})
	tsseWantProviderError(t, res, "insufficient quota")
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > with an accepted-chunk detector > should surface a source error to the consumer after grace resolution without unhandled rejections
func TestTSPortStreamErrorSurfacesSourceErrorAfterGraceResolution(t *testing.T) {
	_, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseAccepted)
		time.Sleep(tsseStall)
		_ = pw.CloseWithError(errors.New("connection reset"))
	})
	if res.err == nil || !strings.Contains(res.err.Error(), "connection reset") {
		t.Fatalf("err = %v, want the source error", res.err)
	}
	if got := strings.Join(tsseRawPayloads(res.chunks), ","); got != "response.created,response.in_progress" {
		t.Fatalf("chunks delivered before the error = %v", got)
	}
}

// TS: packages/openai/src/openai-stream-error.test.ts :: throwIfOpenAIStreamErrorBeforeOutput > with an accepted-chunk detector > should resolve immediately on output without waiting for the grace window
func TestTSPortStreamErrorResolvesImmediatelyOnOutputWithoutWaitingForGrace(t *testing.T) {
	// The whole stream is available at once, so all three chunks arrive in
	// order without any stall; Go's grace window is fixed (TS acceptedGraceMs
	// is a parameter), so the 60 s value of the TS case cannot be set.
	_, res := tsseRun(t, func(pw *io.PipeWriter) {
		tsseWrite(pw, tsseCreated, tsseAccepted, tsseOutput)
		_ = pw.Close()
	})
	if res.err != nil {
		t.Fatal(res.err)
	}
	if got := strings.Join(tsseRawPayloads(res.chunks), ","); got != "response.created,response.in_progress,response.output_item.added" {
		t.Fatalf("raw chunks = %v", got)
	}
}
