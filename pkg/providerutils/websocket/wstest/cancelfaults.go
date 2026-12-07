package wstest

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// faultyAudio is an audio source that idles until ctx ends and whose Cancel
// counts its calls and then faults.
type faultyAudio struct {
	calls *atomic.Int32
	fire  func()
}

func (a faultyAudio) Next(ctx context.Context) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }
func (a faultyAudio) Cancel(error)                             { a.calls.Add(1); a.fire() }

// faultyText is faultyAudio for a speech text source.
type faultyText struct {
	calls *atomic.Int32
	fire  func()
}

func (a faultyText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (a faultyText) Cancel(error) { a.calls.Add(1); a.fire() }

// CancelFaults runs, for a stream whose caller source (audio or text) has a
// Cancel that faults, a panic of any value or runtime.Goexit: the stream calls
// Cancel exactly once when its run ends (round 120: from the guard's done, not a
// defer of the run), and the fault neither keeps the consumer's Next, Close or
// the abort waiting nor leaves a goroutine. Close and a ctx abort both end the
// run.
func CancelFaults(t *testing.T, open Open, greeting ...string) {
	kinds := map[string]func(){
		"panic-string": func() { panic("cancel boom") },
		"panic-error":  func() { panic(errors.New("cancel boom")) },
		"panic-nil":    func() { panic(nil) }, //nolint:govet
		"goexit":       func() { runtime.Goexit() },
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds["panic-"+pv.Name] = func() { panic(v) }
	}
	for name, fire := range kinds {
		for _, mode := range []string{"close", "cancel"} {
			t.Run("cancel-faults-"+name+"-"+mode, func(t *testing.T) {
				base := gosnap.Take()
				srv := Silent(t, greeting...)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var audioCalls, textCalls atomic.Int32
				s, err := open(ctx, srv.URL, Source{Audio: faultyAudio{&audioCalls, fire}, Text: faultyText{&textCalls, fire}})
				if err != nil {
					t.Fatal(err)
				}
				done := Consume(s)
				select {
				case <-srv.Accepted:
				case <-time.After(30 * time.Second):
					t.Fatal("the stream never connected")
				}
				switch mode {
				case "close":
					Within(t, "Close", func() { _ = s.Close() })
					Ended(t, "Next after Close", done)
				case "cancel":
					cancel()
					Ended(t, "Next after the abort", done)
					Within(t, "Close after the abort", func() { _ = s.Close() })
				}
				srv.Close()
				SettledSince(t, base)
				if got := audioCalls.Load() + textCalls.Load(); got != 1 {
					t.Fatalf("the source's Cancel ran %d times, want once", got)
				}
			})
		}
	}
}
