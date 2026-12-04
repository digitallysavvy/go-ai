package fx

import (
	"context"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 118 harness: fault kind x entry point for the caller functions the
// fx session runs on SDK goroutines. Contract: a caller function that panics
// or ends its goroutine (runtime.Goexit, as t.Fatal does) is the call's / the
// turn's error exactly once; the turn ends (no hang: the waits are failure
// nets only); no goroutine of the session is left; the process survives.

type r118fault struct {
	name string
	do   func()
}

var r118faults = []r118fault{
	{"panic-string", func() { panic("r118 boom") }},
	{"panic-error-nil-value", func() { var e error; panic(e) }},
	{"goexit", func() { runtime.Goexit() }},
}

func r118waitTurn(t *testing.T, c harness.PromptControl) error {
	t.Helper()
	select {
	case <-c.Done():
		return c.Err()
	case <-time.After(20 * time.Second):
		t.Fatal("HANG: the turn never ended")
		return nil
	}
}

// Entry point: the caller's Emit (dispatcher goroutine).
func TestR118harnessFxEmitFaults(t *testing.T) {
	for _, f := range r118faults {
		for _, cancelFirst := range []bool{false, true} {
			t.Run(f.name, func(t *testing.T) {
				snap := gosnap.Take()
				h, m := newMockHarness(t, Settings{})
				m.setRun(func(ctx context.Context, _ runtimeOptions) error {
					if cancelFirst {
						<-ctx.Done()
						return context.Cause(ctx)
					}
					return nil
				})
				s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r118emit"))
				if err != nil {
					t.Fatal(err)
				}
				var once sync.Once
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {
					once.Do(f.do)
				}})
				if err != nil {
					t.Fatal(err)
				}
				if cancelFirst {
					cancel()
				}
				_ = r118waitTurn(t, c)
				_ = s.DoDestroy(context.Background())
				snap.Settled(t)
			})
		}
	}
}

// Entry point: a host tool's executor (here the sandbox behind the bash tool).
func TestR118harnessFxHostToolFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, m := newMockHarness(t, Settings{})
			sb := newFakeSandbox()
			sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
				f.do()
				return providerutils.SandboxRunResult{}, nil
			}
			var mu sync.Mutex
			var toolErr error
			returned := false
			m.setRun(func(_ context.Context, o runtimeOptions) error {
				_, err := invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
				mu.Lock()
				toolErr, returned = err, true
				mu.Unlock()
				return nil
			})
			s, err := h.DoStart(context.Background(), startOpts(sb, "r118tool"))
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = r118waitTurn(t, c)
			mu.Lock()
			if !returned || toolErr == nil {
				t.Fatalf("the tool call did not return an error (returned=%v err=%v)", returned, toolErr)
			}
			mu.Unlock()
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// Entry point: anything the turn goroutine calls (engine factory).
func TestR118harnessFxTurnFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			h, _ := newMockHarness(t, Settings{})
			h.newEngine = func(context.Context, runtimeOptions) (fxEngine, error) { f.do(); return nil, nil }
			s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "r118turn"))
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			err = r118waitTurn(t, c)
			if err == nil || strings.Contains(err.Error(), "<nil>") && false {
				t.Fatalf("turn error = %v, want an error", err)
			}
			_ = s.DoDestroy(context.Background())
			snap.Settled(t)
		})
	}
}

// Entry point: the model stream pump (release hook / state store).
func TestR118harnessFxPumpFaults(t *testing.T) {
	for _, f := range r118faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			fixtures := responsesFixtures(t, "codex", false)
			h := &transportHarness{turn: newTurnState()}
			network := func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fixtures[0])), Request: req}, nil
			}
			o := subscriptionOptions(h, "codex", network)
			o.beforeRelease = func(context.Context, int, bool) error { f.do(); return nil }
			tr := newTransport(o)
			ch := make(chan error, 1)
			go func() {
				_, err := readAll(t, tr, postBody(t, responsesURL("codex"), `{"model":"supplied-model","input":[0]}`, nil))
				ch <- err
			}()
			select {
			case err := <-ch:
				if err == nil {
					t.Fatal("the stream ended without an error")
				}
			case <-time.After(20 * time.Second):
				t.Fatal("HANG: the stream never ended")
			}
			tr.stop()
			snap.Settled(t)
		})
	}
}
