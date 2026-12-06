package langchain

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// r120redMode is a LangGraph mode value (a caller's fmt.Stringer) whose String
// faults: ParseLangGraphEvent reads it on the converter goroutine.
type r120redMode struct{ fire func() }

func (m r120redMode) String() string { m.fire(); return "values" }

// drainConverted reads a converted UI stream to its end (bounded) and returns
// the error chunk texts and the errs channel's errors.
func r120redDrain(t *testing.T, chunks <-chan ai.UIMessageChunk, errs <-chan error) (errorChunks []string, errsSeen []error) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for chunks != nil || errs != nil {
		select {
		case c, ok := <-chunks:
			if !ok {
				chunks = nil
				continue
			}
			if c["type"] == "error" {
				errorChunks = append(errorChunks, c["errorText"].(string))
			}
		case e, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			errsSeen = append(errsSeen, e)
		case <-deadline:
			t.Fatal("the UI stream never ended")
		}
	}
	return
}

// Round 120 (RED-2): the converter goroutines of ToUIMessageStreamFromRaw /
// FromAny (and their WithCallbacks forms) call the caller's Stringer.String
// (the mode value of an event). A panic of any value or a runtime.Goexit there
// must be the stream's error (an error chunk, OnError once), not the end of the
// process and not a clean end of the stream.
func TestR120redConverterModeStringerFaults(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		for _, form := range []string{"raw", "any"} {
			k, form := k, form
			cells = append(cells, faultcell.Cell{Name: form + "-" + k.Name, Run: func(t *testing.T) {
				var onError atomic.Int32
				var cause atomic.Value
				cb := &StreamCallbacks{OnError: func(err error) error { onError.Add(1); cause.Store(err.Error()); return nil }}
				mode := r120redMode{fire: k.Fire}
				var chunks <-chan ai.UIMessageChunk
				var errs <-chan error
				if form == "raw" {
					events := make(chan []interface{}, 1)
					events <- []interface{}{mode, map[string]interface{}{}}
					close(events)
					chunks, errs = ToUIMessageStreamFromRawWithCallbacks(context.Background(), events, cb)
				} else {
					events := make(chan interface{}, 1)
					events <- []interface{}{mode, map[string]interface{}{}}
					close(events)
					chunks, errs = ToUIMessageStreamFromAnyWithCallbacks(context.Background(), events, cb)
				}
				errorChunks, errsSeen := r120redDrain(t, chunks, errs)
				if len(errorChunks) != 1 && len(errsSeen) != 1 {
					t.Fatalf("error chunks %q, errs %v: want the fault as the stream's error, once", errorChunks, errsSeen)
				}
				if len(errorChunks) == 1 {
					want := "panicked"
					if k.Name == "goexit" {
						want = "runtime.Goexit"
					}
					if !strings.Contains(errorChunks[0], want) {
						t.Fatalf("error chunk %q, want it to name the %s", errorChunks[0], want)
					}
					if onError.Load() != 1 {
						t.Fatalf("OnError ran %d times, want once", onError.Load())
					}
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
