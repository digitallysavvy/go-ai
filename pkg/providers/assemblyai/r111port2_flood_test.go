package assemblyai

import (
	"encoding/json"
	"io"
	"runtime"
	"testing"
	"time"
)

func r111port2Heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func r111port2TextFrame(t *testing.T, msg map[string]interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(msg)
	if err != nil || len(b) >= 126 {
		t.Fatalf("message too long for a short frame: %v", err)
	}
	return append([]byte{0x81, byte(len(b))}, b...)
}

// An idle consumer behind a flood of two million tiny messages: the run
// goroutine blocks on the part it cannot hand over, nothing is buffered.
func TestR111port2SlowConsumerIsNotBuffered(t *testing.T) {
	f := r111port2TextFrame(t, map[string]interface{}{"type": "Turn", "turn_order": 0, "end_of_turn": false, "transcript": "a"})
	batch := make([]byte, 0, len(f)*1000)
	for i := 0; i < 1000; i++ {
		batch = append(batch, f...)
	}
	frames := make([][]byte, 2000)
	for i := range frames {
		frames[i] = batch
	}
	before := r111port2Heap()
	s := r111port2Open(t, r111port2Server(t, frames...), r111port2Silent{}, nil)
	if p, err := s.Next(); err != nil || p.Type != "stream-start" {
		t.Fatalf("first part %v %v", p, err)
	}
	time.Sleep(3 * time.Second)
	growth := int64(r111port2Heap()) - int64(before)
	t.Logf("heap growth %d KiB", growth>>10)
	if growth > 16<<20 {
		t.Fatalf("heap grew by %d MiB behind an idle consumer", growth>>20)
	}
	r111port2Finish(t, s, true)
}

// A 64 MiB message is refused from its header, without allocating it.
func TestR111port2HugeMessageIsRefusedBeforeItIsRead(t *testing.T) {
	header := []byte{0x81, 127, 0, 0, 0, 0, 0x04, 0, 0, 0}
	before := r111port2Heap()
	s := r111port2Open(t, r111port2Server(t, header), r111port2Silent{}, nil)
	errCh := make(chan error, 1)
	go func() {
		for {
			if _, err := s.Next(); err != nil {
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
	_ = s.Close()
}
