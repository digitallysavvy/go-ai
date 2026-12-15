package ai

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type r3Item struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func r3ArrayDeltas(n int) []string {
	d := []string{`{"elements":[`}
	for i := 0; i < n; i++ {
		sep := ","
		if i == 0 {
			sep = ""
		}
		d = append(d, fmt.Sprintf(`%s{"id":%d,"name":"n%d"}`, sep, i, i))
	}
	return append(d, `]}`)
}

func r3Heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The built-in ArrayOutput log holds each element once: 2,000 one-element
// publications used to keep a full snapshot slice each (about 54 MB, growing 4x
// per doubling); the whole result, replay buffer included, must stay far below.
func TestPartialLogArrayMemoryIsLinear(t *testing.T) {
	out := ArrayOutput[r3Item](ArrayOutputOptions[r3Item]{ElementSchema: schema.NewSimpleJSONSchema(map[string]any{
		"type": "object", "properties": map[string]any{"id": map[string]any{"type": "number"}, "name": map[string]any{"type": "string"}}, "required": []any{"id", "name"}})})
	const n = 2000
	base := r3Heap()
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r3ArrayDeltas(n)...)), Prompt: "p", Output: out})
	used := int64(r3Heap()) - int64(base)
	count := 0
	for _, err := range r.AllPartialOutputs(context.Background()) {
		if err == nil {
			count++
		}
	}
	if count != n+1 {
		t.Errorf("publications = %d, want %d", count, n+1)
	}
	const bound = 15 << 20
	if used > bound {
		t.Errorf("heap held by the finished result = %.1f MB, want under %d MB", float64(used)/1e6, bound>>20)
	}
	runtime.KeepAlive(r)
}

// A low-memory AllPartialOutputs over a long stream: the loop is the stream's
// only consumer, so the producer finishes, and what is retained stays constant
// while the stream grows. Bounds: the unread log entries (48 bytes each, at
// most singleConsumerBufferLimit+2: the chunk buffer holds the producer back
// once that many chunks are unread, and an entry is added just before its
// chunk), the unread chunks (singleConsumerBufferLimit, a few hundred bytes
// each), and the step text (5,000 deltas x 10 bytes, kept by the Output's
// content collection and once more by the log). The heap bound below is that,
// 50 KB of text twice, plus the scripted model stream the test itself holds and
// the runtime's slack: far from the 5,000 entries and parsed values a
// replayable log would hold (several MB, as measured for the normal result).
func TestAllPartialOutputsLowMemoryIsBounded(t *testing.T) {
	const deltas = 5000
	payload := make([]string, deltas)
	for i := range payload {
		payload[i] = "abcdefghij"
	}
	chunks := append(append([]string{`{"value":"`}, payload...), `"}`)
	model := r71streamModel(nil, r87cstreambObjectStep(chunks...))
	base := r3Heap()
	s, err := StreamTextLowMemory(context.Background(), StreamTextOptions{Model: model, Prompt: "p", Output: r87cstreambValueOutput()})
	if err != nil {
		t.Fatal(err)
	}
	var peak uint64
	maxLog, maxChunks, count := 0, 0, 0
	stalled := false
	for v, err := range s.AllPartialOutputs(context.Background()) {
		if err != nil {
			t.Fatalf("error after %d values: %v", count, err)
		}
		_ = v
		count++
		s.r.partials.mu.Lock()
		maxLog = max(maxLog, len(s.r.partials.entries))
		s.r.partials.mu.Unlock()
		if count%500 == 0 {
			if h := r3Heap(); h > peak {
				peak = h
			}
		}
		if count == 100 && !stalled {
			// Stop reading until the producer is held back by the full chunk
			// buffer (no sleep: poll the buffer the producer waits on).
			stalled = true
			deadline := time.Now().Add(10 * time.Second)
			for {
				s.r.chunkBuf.mu.Lock()
				n := len(s.r.chunkBuf.chunks)
				s.r.chunkBuf.mu.Unlock()
				maxChunks = max(maxChunks, n)
				if n >= singleConsumerBufferLimit {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the producer did not run ahead of a reader that stopped reading (chunks buffered: %d)", n)
				}
				runtime.Gosched()
			}
			s.r.partials.mu.Lock()
			maxLog = max(maxLog, len(s.r.partials.entries))
			s.r.partials.mu.Unlock()
		}
	}
	if count != deltas+1 {
		t.Errorf("publications = %d, want %d", count, deltas+1)
	}
	if maxLog > singleConsumerBufferLimit+2 {
		t.Errorf("unread log entries peaked at %d, want at most %d", maxLog, singleConsumerBufferLimit+2)
	}
	if maxChunks > singleConsumerBufferLimit {
		t.Errorf("unread chunks peaked at %d, want at most %d", maxChunks, singleConsumerBufferLimit)
	}
	const bound = 4 << 20
	if used := int64(peak) - int64(base); used > bound {
		t.Errorf("heap above the start while reading = %.2f MB, want under %d MB", float64(used)/1e6, bound>>20)
	}
	t.Logf("log peak %d, chunk peak %d, heap above start %.2f MB", maxLog, maxChunks, float64(int64(peak)-int64(base))/1e6)
	_ = s.r.Close()
}
