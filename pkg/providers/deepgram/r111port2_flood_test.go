package deepgram

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r111port2Heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// A hostile server sends two million one-byte audio frames to a consumer that
// does not read. The queue is bounded by bytes, so the memory held per queued
// frame counts too: the heap must stay far below what one million parts would
// cost (the budget is 1 MiB of audio, which is a million one-byte frames).
func TestR111port2SpeechTinyFrameFloodStaysBounded(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	before := r111port2Heap()
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	c := srv.accept(t)
	frame := r110s3Frame(0x2, []byte{1})
	batch := make([]byte, 0, len(frame)*10000)
	for i := 0; i < 10000; i++ {
		batch = append(batch, frame...)
	}
	go func() {
		for i := 0; i < 200; i++ { // 2,000,000 frames
			if _, err := c.w.Write(batch); err != nil {
				return
			}
		}
	}()
	ev.wait(t, "reader-parked")
	time.Sleep(200 * time.Millisecond)
	after := r111port2Heap()
	growth := int64(after) - int64(before)
	s := res.Stream.(*deepgramSpeechStream)
	s.mu.Lock()
	items := len(s.queue) - s.head
	s.mu.Unlock()
	t.Logf("queued items %d, heap growth %d MiB", items, growth>>20)
	// 16 MiB: generous against the 1 MiB budget plus per-item overhead.
	if growth > 16<<20 {
		t.Fatalf("heap grew by %d MiB with %d queued frames", growth>>20, items)
	}
}
