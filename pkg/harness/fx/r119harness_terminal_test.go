package fx

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Round 119, class "a faulted run publishes a clean end": a fault of the
// caller's code after the last real event is never read as a complete stream
// or turn, whether the consumer was already waiting or arrives late.
func TestR119harnessFxPumpFaultIsNeverACleanEnd(t *testing.T) {
	for _, f := range r118faults {
		for _, late := range []bool{false, true} {
			t.Run(f.name+map[bool]string{false: "/waiting", true: "/late"}[late], func(t *testing.T) {
				fixtures := responsesFixtures(t, "codex", false)
				h := &transportHarness{turn: newTurnState()}
				network := func(req *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixtures[0])), Request: req}, nil
				}
				o := subscriptionOptions(h, "codex", network)
				o.beforeRelease = func(context.Context, int, bool) error { f.do(); return nil }
				tr := newTransport(o)
				defer tr.stop()
				resp, err := tr.fetch(postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil))
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close() //nolint:errcheck
				if late {
					tr.tasks.Wait() // the pump is over before the consumer reads
				}
				done := make(chan error, 1)
				go func() { _, err := io.ReadAll(resp.Body); done <- err }()
				select {
				case err := <-done:
					if err == nil {
						t.Fatal("a faulted stream ended cleanly")
					}
				case <-time.After(20 * time.Second):
					t.Fatal("HANG")
				}
			})
		}
	}
}

// A fault in the turn body while the turn is suspending is the turn's error,
// not the suspension.
func TestR119harnessFxTurnFaultWhileSuspendingIsAnError(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			h, _ := newMockHarness(t, Settings{})
			var sess *libfxSession
			h.newEngine = func(context.Context, runtimeOptions) (fxEngine, error) {
				sess.mu.Lock()
				sess.active.suspending = true
				sess.mu.Unlock()
				f.do()
				return nil, nil
			}
			s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r119susp"))
			if err != nil {
				t.Fatal(err)
			}
			sess = s.(*libfxSession)
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			if err := r118waitTurn(t, c); err == nil {
				t.Fatal("a faulted suspending turn ended cleanly")
			}
			_ = s.DoDestroy(context.Background())
		})
	}
}
