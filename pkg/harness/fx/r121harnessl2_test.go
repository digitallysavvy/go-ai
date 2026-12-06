package fx

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// blockingErr is a caller error whose chosen method blocks until released (or,
// for unwrapSelf, spins inside errors.Is until stopped).
type r121blockingErr struct {
	method   string
	entered  chan struct{}
	release  chan struct{}
	stop     atomic.Bool
	selfSpin bool
}

func (e *r121blockingErr) enter(m string) {
	if e.method != m {
		return
	}
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
}
func (e *r121blockingErr) Error() string { e.enter("Error"); return "blocking" }
func (e *r121blockingErr) Is(error) bool { e.enter("Is"); return false }
func (e *r121blockingErr) As(any) bool   { e.enter("As"); return false }
func (e *r121blockingErr) Unwrap() error {
	if e.selfSpin && !e.stop.Load() {
		select {
		case e.entered <- struct{}{}:
		default:
		}
		return e // errors.Is walks the chain for good
	}
	return nil
}

// A caller error whose Is, As or Error blocks, or whose Unwrap returns itself,
// holds the turn only until the turn's context ends: the call then returns at
// once, failing closed when the protection decision was not made yet. The
// helper left behind finishes once released (checked with -race: it publishes
// under the inspection's lock and nothing reads it unsynchronised).
func TestR121harnessL2BlockedReadIsReleasedByTurnContext(t *testing.T) {
	cases := []struct {
		name          string
		method        string
		self          bool
		wantProtected bool // decision not made when the read blocks in Is / the Unwrap spin
	}{
		{"is-blocks", "Is", false, true},
		{"unwrap-returns-itself", "", true, true},
		{"as-blocks", "As", false, false}, // Is decided (false) first
		{"error-blocks", "Error", false, false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			snap := gosnap.Take()
			e := &r121blockingErr{method: c.method, entered: make(chan struct{}, 1), release: make(chan struct{}), selfSpin: c.self}
			ctx, cancel := context.WithCancel(context.Background())
			got := make(chan *hostToolFailure, 1)
			go func() {
				_, f := callHostTool(func(context.Context, json.RawMessage) (any, error) { return nil, e }, ctx, nil)
				got <- f
			}()
			testwait.Recv(t, e.entered) // the read is inside the caller's method
			cancel()
			f, _ := testwait.Recv(t, got)
			if f == nil {
				t.Fatal("no failure")
			}
			if f.protected != c.wantProtected {
				t.Fatalf("protected = %v, want %v", f.protected, c.wantProtected)
			}
			if c.wantProtected && f.err != errToolErrorUninspectable {
				t.Fatalf("err = %v, want the fixed error", f.err)
			}
			if f.text == "" && f.rich == nil {
				t.Fatal("no text")
			}
			e.stop.Store(true)
			close(e.release)
			snap.Settled(t) // the helper ended once released
		})
	}
}
