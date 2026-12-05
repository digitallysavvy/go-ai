package ai

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// confD: VideoPollOptions.Delay is a caller function; the webhook wait runs it
// on a goroutine the SDK starts. A panic or Goexit there must be the wait's
// error, not the end of the process or a wait that only the timeout ends.
func TestR120confDVideoWebhookDelayFaultIsTheWaitsError(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		k := k
		cells = append(cells, faultcell.Cell{Name: k.Name, Run: func(t *testing.T) {
			var received provider.VideoWebhookReceived = func(ctx context.Context) (*provider.VideoOperationWebhook, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			errc := make(chan error, 1)
			go func() {
				errc <- waitForVideoWebhook(context.Background(), received, 600000, func(context.Context, time.Duration) error { k.Fire(); return nil })
			}()
			select {
			case err := <-errc:
				var f *guard.Fault
				if !errors.As(err, &f) {
					t.Fatalf("err = %v, want the fault", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the webhook wait never returned")
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
