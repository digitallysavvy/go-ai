package deepgram

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 119: the run goroutine of the speech stream faults (a panic in its test
// hook, standing for anything run calls). run's deferred cancel runs before the
// guard reports; a consumer waiting in Next must get the fault, not the
// context.Canceled the run's own cancel would have produced, and never EOF.
func TestR119providersDeepgramSpeechRunFault(t *testing.T) {
	for i := 0; i < 40; i++ {
		prev := deepgramSpeechStreamTestHook
		deepgramSpeechStreamTestHook = func(name string) {
			if name == "keepalive:armed" {
				panic("run fault")
			}
		}
		srv := r110s3NewServer(t)
		m := r110s3Model(srv, "flux", Config{})
		res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: r110s3NewText(), Voice: "haley"})
		deepgramSpeechStreamTestHook = prev
		if err != nil {
			t.Fatal(err)
		}
		_ = srv.accept(t)
		var last error
		for {
			_, e := res.Stream.Next()
			if e != nil {
				last = e
				break
			}
		}
		if last == nil || errors.Is(last, io.EOF) || errors.Is(last, context.Canceled) || !strings.Contains(last.Error(), "panicked") {
			t.Fatalf("#%d: Next = %v, want the fault of run", i, last)
		}
		_ = res.Stream.Close()
	}
}
