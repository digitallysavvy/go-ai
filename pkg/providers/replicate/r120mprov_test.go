package replicate

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 120: the cancel request runs under guard.Go whose done releases the
// request's timeout context, after a panic or a runtime.Goexit of the caller's
// transport as after a normal return (the old deferred cancel did it for the
// panic; a Goexit ended the goroutine inside the same defer chain).
func TestR120mprovCancelPredictionReleasesItsContext(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range append([]faultcell.Fault{{Name: "return", Fire: func() {}}}, faultcell.Faults...) {
		f := f
		cells = append(cells, faultcell.Cell{Name: "release/" + f.Name, Run: func(t *testing.T) {
			ctxCh := make(chan context.Context, 1)
			p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				ctxCh <- r.Context()
				f.Fire()
				return replicateJSONResponse(200, `{}`), nil
			})
			NewImageModel(p, "owner/model").cancelPrediction(context.Background(), "p1")
			ctx := <-ctxCh
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("the cancel request context was never released")
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
