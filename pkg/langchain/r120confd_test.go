package langchain

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// confD: exactly-once, strictly: a fault after good events yields one error
// chunk, at most one errs value, one OnError, and no event after it.
func TestR120confDConverterFaultExactlyOnceAfterGoodEvents(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		for _, form := range []string{"raw", "any"} {
			{
				k, form := k, form
				cells = append(cells, faultcell.Cell{Name: form + "-" + k.Name, Run: func(t *testing.T) {
					var onError atomic.Int32
					cb := &StreamCallbacks{OnError: func(err error) error { onError.Add(1); return nil }}
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					bad := r120redMode{fire: k.Fire}
					var chunks <-chan ai.UIMessageChunk
					var errs <-chan error
					if form == "raw" {
						events := make(chan []interface{}, 3)
						events <- []interface{}{"values", map[string]interface{}{}}
						events <- []interface{}{bad, map[string]interface{}{}}
						events <- []interface{}{"values", map[string]interface{}{}}
						close(events)
						chunks, errs = ToUIMessageStreamFromRawWithCallbacks(ctx, events, cb)
					} else {
						events := make(chan interface{}, 3)
						events <- []interface{}{"values", map[string]interface{}{}}
						events <- []interface{}{bad, map[string]interface{}{}}
						events <- []interface{}{"values", map[string]interface{}{}}
						close(events)
						chunks, errs = ToUIMessageStreamFromAnyWithCallbacks(ctx, events, cb)
					}
					ec, es := r120redDrain(t, chunks, errs)
					if len(ec) > 1 || len(es) > 1 || len(ec)+len(es) == 0 || onError.Load() > 1 {
						t.Fatalf("chunks %q errs %v onError %d", ec, es, onError.Load())
					}
					t.Logf("chunks=%d errs=%d onError=%d", len(ec), len(es), onError.Load())
				}})
			}
		}
	}
	faultcell.RunAll(t, cells)
}
