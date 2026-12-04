package replicate

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 118 caller sweep: the best-effort prediction cancel runs the caller's
// HTTP client on a goroutine of its own. A fault there (every error of the
// cancel is ignored by design) must not end the process, and the goroutine
// ends (faultcell checks the leak).
func TestR118callersweepReplicateCancelPredictionCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		f := f
		cells = append(cells, faultcell.Cell{Name: "cancel/roundtrip/" + f.Name, Run: func(t *testing.T) {
			called := make(chan struct{}, 1)
			p := newReplicateProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				called <- struct{}{}
				f.Fire()
				return replicateJSONResponse(200, `{}`), nil
			})
			NewImageModel(p, "owner/model").cancelPrediction(context.Background(), "p1")
			select {
			case <-called:
			case <-time.After(10 * time.Second):
				t.Fatal("the cancel request never ran")
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
