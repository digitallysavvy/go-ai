package mcp

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// receiveFailsTransport is the scripted transport whose Receive fails with err
// once fail is closed; tools/list is sent but never answered, and listSent is
// closed when it was sent.
type receiveFailsTransport struct {
	*tsMockTransport
	err      error
	fail     chan struct{}
	listSent chan struct{}
}

func newReceiveFailsTransport(err error) *receiveFailsTransport {
	d := &receiveFailsTransport{tsMockTransport: newTSMockTransport(), err: err, fail: make(chan struct{}), listSent: make(chan struct{})}
	d.hook = func(msg *MCPMessage, _ *tsMockTransport) (bool, error) {
		if msg.Method == "tools/list" {
			close(d.listSent)
			return true, nil
		}
		return false, nil
	}
	return d
}

func (d *receiveFailsTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case m := <-d.out:
		return m, nil
	case <-d.fail:
		return nil, d.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// startPendingList connects, starts a tools/list call the transport never
// answers, and returns the call's result channel once the request is sent.
func startPendingList(t *testing.T, d *receiveFailsTransport, cfg MCPClientConfig) <-chan error {
	t.Helper()
	c := tsConnect(t, d, cfg)
	res := make(chan error, 1)
	go func() { _, err := c.ListTools(t.Context()); res <- err }()
	select {
	case <-d.listSent:
	case <-time.After(5 * time.Second):
		t.Fatal("tools/list was never sent")
	}
	return res
}

// A Receive error marks the connection lost before OnError (caller code) runs:
// an OnError that blocks must not stall the calls waiting for a response.
func TestMCPClientBlockingOnErrorDoesNotStallPendingCalls(t *testing.T) {
	d := newReceiveFailsTransport(errors.New("boom"))
	block := make(chan struct{})
	defer close(block)
	entered := make(chan struct{}, 4)
	res := startPendingList(t, d, MCPClientConfig{OnError: func(error) { entered <- struct{}{}; <-block }})
	close(d.fail)
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("pending call returned no error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the pending call is still stalled while OnError blocks")
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("OnError was never called")
	}
}

// OnError fires exactly once for a Receive error whatever it does: returns,
// panics, or ends its goroutine (runtime.Goexit), and the pending call is
// released in each case.
func TestMCPClientOnErrorOnceWhateverItDoes(t *testing.T) {
	for _, mode := range []string{"returns", "panics", "goexit"} {
		t.Run(mode, func(t *testing.T) {
			d := newReceiveFailsTransport(errors.New("boom"))
			baseline := countGoroutines("(*MCPClient).receiveLoop")
			var calls atomic.Int32
			res := startPendingList(t, d, MCPClientConfig{OnError: func(error) {
				calls.Add(1)
				switch mode {
				case "panics":
					panic("OnError panicked")
				case "goexit":
					runtime.Goexit()
				}
			}})
			close(d.fail)
			select {
			case <-res:
			case <-time.After(3 * time.Second):
				t.Fatal("the pending call was not released")
			}
			if !waitFor(5*time.Second, func() bool { return countGoroutines("(*MCPClient).receiveLoop") <= baseline }) {
				t.Fatal("the receive loop did not end")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("OnError calls = %d, want 1", got)
			}
		})
	}
}

// The "Request timed out after 0ms" error (the total timeout is used up before
// a round starts) has the same shape as every other request timeout: an
// *MCPClientError with the TS text, a *TimeoutError cause, and nothing in the
// chain that is a context deadline.
func TestInputRequiredExhaustedTotalTimeoutIsRequestTimeout(t *testing.T) {
	c, _ := r85toolsSetup(t,
		`{"resultType":"input_required","inputRequests":{"confirm":`+r85toolsElicitation+`}}`,
		r85toolsComplete,
	)
	c.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
		return ElicitResult{Action: "accept", Content: map[string]interface{}{}}, nil
	})
	// the first two readings are the start and the first round; the next one,
	// at the second round, is far past the total timeout
	base := time.Now()
	var reads atomic.Int32
	orig := inputRequiredClock
	inputRequiredClock = func() time.Time {
		if reads.Add(1) <= 2 {
			return base
		}
		return base.Add(time.Minute)
	}
	t.Cleanup(func() { inputRequiredClock = orig })
	ctx := WithRequestOptions(context.Background(), RequestOptions{MaxTotalTimeoutMS: 30000})
	_, err := c.CallTool(ctx, "deploy", nil)
	tsAssertRequestTimeout(t, err, 0)
}
