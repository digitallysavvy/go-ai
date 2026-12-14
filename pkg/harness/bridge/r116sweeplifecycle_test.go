package bridge

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"sync"
	"testing"
	"time"
)

// Round 116 lifecycle sweep: ExperimentalUserMessageSubmitter. Every exit of a
// pending message (accepted, rejected, send failure, ctx cancel, Close with
// and without an error, a response racing Close) releases the waiter with a
// definite result and leaves the pending map empty.
func TestR116SweepLifecycleUserMessageSubmitter(t *testing.T) {
	type env struct {
		s      *ExperimentalUserMessageSubmitter
		sent   chan UserMessageCommand
		respFn func(*UserMessageResponse)
		recon  func()
		fail   func() error
		mu     sync.Mutex
	}
	newEnv := func() *env {
		e := &env{sent: make(chan UserMessageCommand, 16)}
		e.s = NewExperimentalUserMessageSubmitter(ExperimentalUserMessageSubmitterOptions{
			Send: func(c UserMessageCommand) error {
				e.mu.Lock()
				f := e.fail
				e.mu.Unlock()
				if f != nil {
					if err := f(); err != nil {
						return err
					}
				}
				e.sent <- c
				return nil
			},
			OnResponse:  func(fn func(*UserMessageResponse)) func() { e.respFn = fn; return func() {} },
			OnReconnect: func(fn func()) func() { e.recon = fn; return func() {} },
		})
		return e
	}
	pendingLen := func(e *env) int { e.s.mu.Lock(); defer e.s.mu.Unlock(); return len(e.s.pending) + len(e.s.order) }
	submit := func(e *env, ctx context.Context) <-chan error {
		ch := make(chan error, 1)
		go func() { ch <- e.s.Submit(ctx, "hi") }()
		return ch
	}
	wait := func(t *testing.T, ch <-chan error, what string) error {
		t.Helper()
		select {
		case err := <-ch:
			return err
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: Submit never returned", what)
			return nil
		}
	}

	cases := map[string]func(t *testing.T, e *env){
		"accepted": func(t *testing.T, e *env) {
			ch := submit(e, context.Background())
			c, _ := testwait.Recv(t, e.sent)
			e.respFn(&UserMessageResponse{MessageID: c.MessageID, Accepted: true})
			if err := wait(t, ch, "accepted"); err != nil {
				t.Fatal(err)
			}
		},
		"rejected": func(t *testing.T, e *env) {
			ch := submit(e, context.Background())
			c, _ := testwait.Recv(t, e.sent)
			e.respFn(&UserMessageResponse{MessageID: c.MessageID, Accepted: false})
			if err := wait(t, ch, "rejected"); err == nil {
				t.Fatal("rejected message returned nil")
			}
		},
		"send-fails": func(t *testing.T, e *env) {
			e.fail = func() error { return errors.New("closed") }
			if err := wait(t, submit(e, context.Background()), "send-fails"); err == nil {
				t.Fatal("failed send returned nil")
			}
		},
		"ctx-cancel": func(t *testing.T, e *env) {
			ctx, cancel := context.WithCancel(context.Background())
			ch := submit(e, ctx)
			testwait.Recv(t, e.sent)
			cancel()
			if err := wait(t, ch, "ctx-cancel"); err == nil {
				t.Fatal("cancelled Submit returned nil")
			}
		},
		"close-nil": func(t *testing.T, e *env) {
			ch := submit(e, context.Background())
			testwait.Recv(t, e.sent)
			e.s.Close(nil)
			if err := wait(t, ch, "close-nil"); !errors.Is(err, ErrUserMessageTurnDone) {
				t.Fatalf("Close(nil) released the waiter with %v", err)
			}
		},
		"close-err-then-submit": func(t *testing.T, e *env) {
			ch := submit(e, context.Background())
			testwait.Recv(t, e.sent)
			boom := errors.New("boom")
			e.s.Close(boom)
			if err := wait(t, ch, "close-err"); !errors.Is(err, boom) {
				t.Fatalf("released with %v", err)
			}
			if err := e.s.Submit(context.Background(), "late"); !errors.Is(err, ErrUserMessagesClosed) {
				t.Fatalf("Submit after Close = %v", err)
			}
		},
		"response-races-close": func(t *testing.T, e *env) {
			for i := 0; i < 50; i++ {
				e2 := newEnv()
				ch := submit(e2, context.Background())
				c, _ := testwait.Recv(t, e2.sent)
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); e2.respFn(&UserMessageResponse{MessageID: c.MessageID, Accepted: true}) }()
				go func() { defer wg.Done(); e2.s.Close(nil) }()
				wg.Wait()
				_ = wait(t, ch, "response-races-close")
				if n := pendingLen(e2); n != 0 {
					t.Fatalf("pending = %d", n)
				}
			}
		},
		"reconnect-resend-then-close": func(t *testing.T, e *env) {
			ch := submit(e, context.Background())
			testwait.Recv(t, e.sent)
			e.recon()
			testwait.Recv(t, e.sent) // resent with the same id
			e.s.Close(nil)
			_ = wait(t, ch, "reconnect")
			e.recon() // a reconnect after Close sends nothing and does not panic
			select {
			case c := <-e.sent:
				t.Fatalf("reconnect after Close re-sent %v", c)
			case <-time.After(30 * time.Millisecond):
			}
		},
		"close-twice-concurrently": func(t *testing.T, e *env) {
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); e.s.Close(nil) }()
			}
			wg.Wait()
		},
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			fn(t, e)
			if n := pendingLen(e); n != 0 {
				t.Fatalf("%d pending entries left", n)
			}
		})
	}
}

func TestR116SweepLifecycleOnCloseUnsubscribe(t *testing.T) {
	c := newConnector()
	ch := newTestChannel(t, c, nil)
	base := ch.CloseHandlerCount()
	called := make(chan string, 4)
	unsubA := ch.OnClose(func(_ int, reason string) { called <- "a:" + reason })
	_ = ch.OnClose(func(_ int, reason string) { called <- "b:" + reason })
	if ch.CloseHandlerCount() != base+2 {
		t.Fatalf("handlers = %d", ch.CloseHandlerCount())
	}
	unsubA()
	unsubA() // idempotent
	if ch.CloseHandlerCount() != base+1 {
		t.Fatalf("after unsubscribe: handlers = %d", ch.CloseHandlerCount())
	}
	ch.Close()
	select {
	case got := <-called:
		if got != "b:"+CloseReasonClosed {
			t.Fatalf("got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("remaining handler never ran")
	}
	select {
	case got := <-called:
		t.Fatalf("unsubscribed handler ran: %q", got)
	case <-time.After(50 * time.Millisecond):
	}
}
