package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// tsPortV060CoreDrain reads a UI message stream to its end and returns the
// chunks and the stream errors.
func tsPortV060CoreDrain(out <-chan UIMessageChunk, errCh <-chan error) ([]UIMessageChunk, []error) {
	var chunks []UIMessageChunk
	for c := range out {
		chunks = append(chunks, c)
	}
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	return chunks, errs
}

// tsPortV060CoreRecv reads one chunk with a watchdog.
func tsPortV060CoreRecv(t *testing.T, out <-chan UIMessageChunk) UIMessageChunk {
	t.Helper()
	select {
	case c, ok := <-out:
		if !ok {
			t.Fatal("stream closed before the next chunk")
		}
		return c
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a chunk")
	}
	return nil
}

func tsPortV060CoreSend(t *testing.T, ch chan<- UIMessageChunk, c UIMessageChunk) {
	t.Helper()
	select {
	case ch <- c:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out sending a chunk to a merged source")
	}
}

// Go: a merged source that errors is a chunk channel plus an error channel
// (MergeWithErrors); chunks are sent and read one at a time so the order is
// the TS order.
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should add error parts when stream errors
func TestTSPortV060CoreCreateUIStreamMergedStreamErrorAddsErrorPart(t *testing.T) {
	s1, s2 := make(chan UIMessageChunk), make(chan UIMessageChunk)
	e1 := make(chan error, 1)
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			w.MergeWithErrors(s1, e1)
			w.Merge(s2)
		},
		OnError: func(error) string { return "error-message" },
	})
	var got []UIMessageChunk
	delta := func(id, d string) UIMessageChunk { return UIMessageChunk{"type": "text-delta", "id": id, "delta": d} }
	for _, step := range []struct {
		ch chan UIMessageChunk
		c  UIMessageChunk
	}{{s1, delta("1", "1a")}, {s2, delta("2", "2a")}, {s2, delta("2", "2b")}} {
		tsPortV060CoreSend(t, step.ch, step.c)
		got = append(got, tsPortV060CoreRecv(t, out))
	}
	close(s2)
	e1 <- errors.New("1-error")
	close(s1)
	got = append(got, tsPortV060CoreRecv(t, out))
	rest, errs := tsPortV060CoreDrain(out, errCh)
	if len(rest) != 0 || len(errs) != 0 {
		t.Fatalf("after the error part: chunks %v, errors %v", rest, errs)
	}
	r75streamAssertJSON(t, "chunks", got, `[
		{"delta":"1a","id":"1","type":"text-delta"},
		{"delta":"2a","id":"2","type":"text-delta"},
		{"delta":"2b","id":"2","type":"text-delta"},
		{"errorText":"error-message","type":"error"}]`)
}

func tsPortV060CoreExecuteThrows(t *testing.T) {
	t.Helper()
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(UIMessageStreamWriter) { panic(errors.New("execute-error")) },
		OnError: func(error) string { return "error-message" },
	})
	chunks, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 {
		t.Fatalf("stream errors = %v", errs)
	}
	r75streamAssertJSON(t, "chunks", chunks, `[{"errorText":"error-message","type":"error"}]`)
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should add error parts when execute throws
func TestTSPortV060CoreCreateUIStreamExecuteThrowsAddsErrorPart(t *testing.T) {
	tsPortV060CoreExecuteThrows(t)
}

// Go has no promise: an Execute that fails is the same panic, so the input is the
// same as the synchronous case.
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should add error parts when execute throws with promise
func TestTSPortV060CoreCreateUIStreamExecuteThrowsWithPromiseAddsErrorPart(t *testing.T) {
	tsPortV060CoreExecuteThrows(t)
}

// Go: a locked ReadableStream (getReader TypeError) is a merge source that cannot
// be read; the nearest Go input is a nil channel, which Merge reports through
// onError once. The error chunk is written at the Merge call, so it comes before
// the text-start written after it (TS: after it); the set of chunks and the
// single onError call are asserted, not the order.
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should handle reader acquisition errors without interrupting execute
func TestTSPortV060CoreCreateUIStreamMergeFailureDoesNotInterruptExecute(t *testing.T) {
	var mu sync.Mutex
	var onErrorCalls []error
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			w.Merge(nil)
			w.Write(UIMessageChunk{"type": "text-start", "id": "1"})
		},
		OnError: func(err error) string {
			mu.Lock()
			defer mu.Unlock()
			onErrorCalls = append(onErrorCalls, err)
			return "merge-error"
		},
	})
	chunks, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 {
		t.Fatalf("stream errors = %v", errs)
	}
	got := map[string]bool{}
	for _, c := range chunks {
		b := r71streamJSON(t, c)
		got[b] = true
	}
	want := map[string]bool{`{"id":"1","type":"text-start"}`: true, `{"errorText":"merge-error","type":"error"}`: true}
	if len(chunks) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %v, want the text-start and the merge error", chunks)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(onErrorCalls) != 1 {
		t.Fatalf("onError calls = %d, want exactly 1", len(onErrorCalls))
	}
}

// Go: as above, the merge source is a nil channel and the merge is made while
// Execute is still running (TS: execute returns a promise that is still pending).
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should handle reader acquisition errors when merging after execute returns
func TestTSPortV060CoreCreateUIStreamMergeFailureAfterExecuteReturnsWriter(t *testing.T) {
	var mu sync.Mutex
	var onErrorCalls []error
	release := make(chan struct{})
	writerCh := make(chan UIMessageStreamWriter, 1)
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			writerCh <- w
			<-release
		},
		OnError: func(err error) string {
			mu.Lock()
			defer mu.Unlock()
			onErrorCalls = append(onErrorCalls, err)
			return "merge-error"
		},
	})
	w := <-writerCh
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Merge(nil)
	}()
	first := tsPortV060CoreRecv(t, out)
	<-done
	close(release)
	rest, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 || len(rest) != 0 {
		t.Fatalf("after the merge error: chunks %v, errors %v", rest, errs)
	}
	r75streamAssertJSON(t, "chunks", []UIMessageChunk{first}, `[{"errorText":"merge-error","type":"error"}]`)
	mu.Lock()
	defer mu.Unlock()
	if len(onErrorCalls) != 1 {
		t.Fatalf("onError calls = %d, want exactly 1", len(onErrorCalls))
	}
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should suppress error when writing to closed stream
func TestTSPortV060CoreCreateUIStreamWriteToClosedStreamIsSuppressed(t *testing.T) {
	writerCh := make(chan UIMessageStreamWriter, 1)
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			w.Write(UIMessageChunk{"type": "text-delta", "id": "1", "delta": "1a"})
			writerCh <- w
		},
	})
	chunks, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 {
		t.Fatalf("stream errors = %v", errs)
	}
	r75streamAssertJSON(t, "chunks", chunks, `[{"delta":"1a","id":"1","type":"text-delta"}]`)
	// A write after the stream has closed must not panic (TS: not.toThrow).
	(<-writerCh).Write(UIMessageChunk{"type": "text-delta", "id": "1", "delta": "1b"})
}

func tsPortV060CoreMessageIDStream(t *testing.T, start UIMessageChunk, wantStart string, wantMessageID string) {
	t.Helper()
	var mu sync.Mutex
	var recorded []map[string]interface{}
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) { w.Write(start) },
		OriginalMessages: []UIMessageChunk{
			{"id": "0", "role": "user", "parts": []interface{}{map[string]interface{}{"type": "text", "text": "0a"}}},
		},
		OnFinish: func(e map[string]interface{}) {
			mu.Lock()
			defer mu.Unlock()
			recorded = append(recorded, e)
		},
		GenerateMessageID: r75streamIDGen("response-message-id"),
	})
	chunks, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 {
		t.Fatalf("stream errors = %v", errs)
	}
	r75streamAssertJSON(t, "chunks", chunks, `[`+wantStart+`]`)
	assistant := `{"id":"` + wantMessageID + `","parts":[],"role":"assistant"}`
	mu.Lock()
	defer mu.Unlock()
	r75streamAssertJSON(t, "recorded", recorded, `[{"finishReason":null,"isAborted":false,"isContinuation":false,`+
		`"messages":[{"id":"0","parts":[{"text":"0a","type":"text"}],"role":"user"},`+assistant+`],`+
		`"outcome":{"status":"unknown"},"responseMessage":`+assistant+`}]`)
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should inject a messageId into the stream when originalMessages are provided
func TestTSPortV060CoreCreateUIStreamInjectsMessageIDWithOriginalMessages(t *testing.T) {
	tsPortV060CoreMessageIDStream(t, UIMessageChunk{"type": "start"},
		`{"messageId":"response-message-id","type":"start"}`, "response-message-id")
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > should keep existing messageId from start chunk when originalMessages are provided
func TestTSPortV060CoreCreateUIStreamKeepsExistingStartMessageID(t *testing.T) {
	tsPortV060CoreMessageIDStream(t, UIMessageChunk{"type": "start", "messageId": "existing-message-id"},
		`{"messageId":"existing-message-id","type":"start"}`, "existing-message-id")
}

// Go: a frozen object has no Go form; the equivalent is that the chunk map the
// caller wrote is left unchanged while the stream carries a copy with the id.
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > injects message IDs without mutating frozen start chunks
func TestTSPortV060CoreCreateUIStreamInjectsMessageIDWithoutMutatingStartChunk(t *testing.T) {
	startChunk := UIMessageChunk{"type": "start"}
	var mu sync.Mutex
	var ends []map[string]interface{}
	out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
			w.Write(startChunk)
		},
		GenerateMessageID: r75streamIDGen("generated-message-id"),
		OnEnd: func(e map[string]interface{}) {
			mu.Lock()
			defer mu.Unlock()
			ends = append(ends, e)
		},
	})
	chunks, errs := tsPortV060CoreDrain(out, errCh)
	if len(errs) != 0 {
		t.Fatalf("stream errors = %v", errs)
	}
	r75streamAssertJSON(t, "chunks", chunks, `[{"type":"start","messageId":"generated-message-id"}]`)
	r75streamAssertJSON(t, "start chunk", startChunk, `{"type":"start"}`)
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 {
		t.Fatalf("onEnd calls = %d, want 1", len(ends))
	}
	r75streamAssertJSON(t, "outcome", ends[0]["outcome"], `{"status":"completed"}`)
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > reports errors thrown by onError as failed exactly once
func TestTSPortV060CoreCreateUIStreamOnErrorFailureFailsOnce(t *testing.T) {
	failing := map[string]func(UIMessageStreamWriter){
		"execute failure": func(UIMessageStreamWriter) { panic(errors.New("execute failure")) },
		"merged stream failure": func(w UIMessageStreamWriter) {
			src := make(chan UIMessageChunk)
			close(src)
			errs := make(chan error, 1)
			errs <- errors.New("merged stream failure")
			w.MergeWithErrors(src, errs)
		},
	}
	for name, execute := range failing {
		t.Run(name, func(t *testing.T) {
			onErrorErr := errors.New("onError failure")
			var mu sync.Mutex
			var ends []map[string]interface{}
			out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
				Execute: execute,
				OnError: func(error) string { panic(onErrorErr) },
				OnEnd: func(e map[string]interface{}) {
					mu.Lock()
					defer mu.Unlock()
					ends = append(ends, e)
				},
			})
			_, errs := tsPortV060CoreDrain(out, errCh)
			if len(errs) != 1 || !errors.Is(errs[0], onErrorErr) {
				t.Fatalf("stream errors = %v, want [onError failure]", errs)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(ends) != 1 {
				t.Fatalf("onEnd calls = %d, want 1", len(ends))
			}
			outcome, _ := ends[0]["outcome"].(map[string]interface{})
			if outcome["status"] != "failed" || outcome["error"] != error(onErrorErr) || len(outcome) != 2 {
				t.Fatalf("outcome = %#v, want failed with the onError error", outcome)
			}
		})
	}
}

// TS: packages/ai/src/ui-message-stream/create-ui-message-stream.test.ts :: createUIMessageStream > reports operation outcomes without inferring failure from error chunks
func TestTSPortV060CoreCreateUIStreamOperationOutcomes(t *testing.T) {
	type observation struct {
		ChunkTypes   []string
		OnEndCalls   int
		IsAborted    bool
		Status       string
		ErrorMessage string
	}
	observe := func(t *testing.T, execute func(UIMessageStreamWriter)) observation {
		t.Helper()
		var mu sync.Mutex
		var obs observation
		out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
			Execute: execute,
			OnError: func(err error) string { return err.Error() },
			OnEnd: func(e map[string]interface{}) {
				mu.Lock()
				defer mu.Unlock()
				obs.OnEndCalls++
				obs.IsAborted, _ = e["isAborted"].(bool)
				outcome, _ := e["outcome"].(map[string]interface{})
				obs.Status, _ = outcome["status"].(string)
				if err, ok := outcome["error"].(error); ok && obs.Status == "failed" {
					obs.ErrorMessage = err.Error()
				}
			},
		})
		chunks, errs := tsPortV060CoreDrain(out, errCh)
		if len(errs) != 0 {
			t.Fatalf("stream errors = %v", errs)
		}
		for _, c := range chunks {
			obs.ChunkTypes = append(obs.ChunkTypes, c["type"].(string))
		}
		mu.Lock()
		defer mu.Unlock()
		return obs
	}
	failedMerge := func(message string) func(UIMessageStreamWriter) {
		return func(w UIMessageStreamWriter) {
			src := make(chan UIMessageChunk)
			close(src)
			errs := make(chan error, 1)
			errs <- errors.New(message)
			w.MergeWithErrors(src, errs)
		}
	}
	errType := []string{"error"}
	for _, c := range []struct {
		name    string
		execute func(UIMessageStreamWriter)
		want    observation
	}{
		{"undeclaredEof", func(UIMessageStreamWriter) {}, observation{OnEndCalls: 1, Status: "unknown"}},
		{"errorChunk", func(w UIMessageStreamWriter) {
			w.Write(UIMessageChunk{"type": "error", "errorText": "recoverable error"})
		}, observation{ChunkTypes: errType, OnEndCalls: 1, Status: "unknown"}},
		{"declaredCompleted", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
		}, observation{OnEndCalls: 1, Status: "completed"}},
		{"declaredCompletedBeforeFailed", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: errors.New("ignored")})
		}, observation{OnEndCalls: 1, Status: "completed"}},
		{"declaredFailed", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: errors.New("declared failure")})
		}, observation{OnEndCalls: 1, Status: "failed", ErrorMessage: "declared failure"}},
		{"declaredAborted", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeAborted})
		}, observation{OnEndCalls: 1, IsAborted: true, Status: "aborted"}},
		{"executeRejection", func(UIMessageStreamWriter) { panic(errors.New("execute failure")) },
			observation{ChunkTypes: errType, OnEndCalls: 1, Status: "failed", ErrorMessage: "execute failure"}},
		{"executeRejectionAfterCompleted", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
			panic(errors.New("execute failure after completion"))
		}, observation{ChunkTypes: errType, OnEndCalls: 1, Status: "failed", ErrorMessage: "execute failure after completion"}},
		{"mergedStreamRejection", failedMerge("merged stream failure"),
			observation{ChunkTypes: errType, OnEndCalls: 1, Status: "failed", ErrorMessage: "merged stream failure"}},
		{"mergedStreamRejectionAfterCompleted", func(w UIMessageStreamWriter) {
			w.SetOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
			failedMerge("merged stream failure after completion")(w)
		}, observation{ChunkTypes: errType, OnEndCalls: 1, Status: "failed", ErrorMessage: "merged stream failure after completion"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := observe(t, c.execute); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("observation = %+v, want %+v", got, c.want)
			}
		})
	}
}
