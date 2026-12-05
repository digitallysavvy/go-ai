package deepgram

import (
	"context"
	"io"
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

// r111port2Flood is 2,000,000 copies of one tiny server message, as 2000
// batches of 1000.
func r111port2Flood(t *testing.T, msg map[string]interface{}) [][]byte {
	t.Helper()
	f := r110s3Frame(0x1, mustJSON(msg))
	batch := make([]byte, 0, len(f)*1000)
	for i := 0; i < 1000; i++ {
		batch = append(batch, f...)
	}
	out := make([][]byte, 2000)
	for i := range out {
		out[i] = batch
	}
	return out
}

// A consumer that never reads while the server floods tiny messages: the run
// goroutine blocks on the part it cannot hand over, so nothing is buffered
// beyond the socket (the heap stays flat), and Close still ends everything.
func TestR111port2TranscriptionSlowConsumerIsNotBuffered(t *testing.T) {
	cases := map[string]map[string]interface{}{
		"nova": {"type": "Metadata", "duration": 2},
		"flux": r110s2Turn("Update", "a", nil),
	}
	for kind, msg := range cases {
		t.Run(kind, func(t *testing.T) {
			base, accepted := r111portDeaf(t, r111port2Flood(t, msg)...)
			before := r111port2Heap()
			s := r111port2Open(t, kind, base, r111port2Silent{}, nil)
			r111port2Accept(t, accepted)
			if err := s.next(); err != nil { // stream-start; then the consumer goes idle
				t.Fatal(err)
			}
			time.Sleep(3 * time.Second) // the flood starts after one second
			growth := int64(r111port2Heap()) - int64(before)
			t.Logf("heap growth %d KiB", growth>>10)
			if growth > 16<<20 {
				t.Fatalf("heap grew by %d MiB behind an idle consumer", growth>>20)
			}
			done := make(chan struct{})
			go func() { _ = s.close(); close(done) }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("Close did not return")
			}
			r111port2Drain(t, s, "after Close")
		})
	}
}

// A 64 MiB message (over the 32 MiB read limit) is refused from its header: the
// stream fails and the payload is never allocated.
func TestR111port2HugeMessageIsRefusedBeforeItIsRead(t *testing.T) {
	header := []byte{0x81, 127, 0, 0, 0, 0, 0x04, 0, 0, 0} // text, 64 MiB payload, no payload bytes
	for _, kind := range []string{"nova", "flux", "speech"} {
		t.Run(kind, func(t *testing.T) {
			base, accepted := r111portDeaf(t, header)
			before := r111port2Heap()
			s := r111port2Open(t, kind, base, r111port2Silent{}, nil)
			r111port2Accept(t, accepted)
			errCh := make(chan error, 1)
			go func() {
				for {
					if err := s.next(); err != nil {
						errCh <- err
						return
					}
				}
			}()
			select {
			case err := <-errCh:
				if err == io.EOF {
					t.Fatal("the stream ended cleanly on an oversized message")
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the stream did not fail")
			}
			if growth := int64(r111port2Heap()) - int64(before); growth > 16<<20 {
				t.Fatalf("heap grew by %d MiB", growth>>20)
			}
			_ = s.close()
		})
	}
}
