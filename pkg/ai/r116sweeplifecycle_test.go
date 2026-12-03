package ai

// Round 116 lifecycle sweep for RealtimeSession: every exit event (startup
// send failure, peer EOF, send failure, Close during Read / Send, ctx cancel,
// stuck finalization) must end with a definite result, a closed connection
// and no goroutine of the session left behind.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116rtModel struct {
	mockRealtimeModel
	finalize string
}

func (m r116rtModel) RealtimeLifecycle() provider.RealtimeLifecycle {
	return provider.RealtimeLifecycle{FinalizationEventType: m.finalize}
}

type r116rtConn struct {
	mu        sync.Mutex
	in        chan []byte
	closed    chan struct{}
	closeOnce sync.Once
	sendErr   error
	blockSend bool // Send blocks until the conn is closed
	sent      int
}

func newR116rtConn() *r116rtConn {
	return &r116rtConn{in: make(chan []byte, 16), closed: make(chan struct{})}
}

func (c *r116rtConn) Send(ctx context.Context, b []byte) error {
	c.mu.Lock()
	err, block := c.sendErr, c.blockSend
	c.sent++
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if block {
		select {
		case <-c.closed:
			return errors.New("closed")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (c *r116rtConn) Receive(ctx context.Context) ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *r116rtConn) Close() error { c.closeOnce.Do(func() { close(c.closed) }); return nil }
func (c *r116rtConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func r116aiGoroutines() map[string]bool {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	out := map[string]bool{}
	for _, blk := range strings.Split(string(buf), "\n\n") {
		if (strings.Contains(blk, "pkg/ai.(*RealtimeSession)") || strings.Contains(blk, "pkg/ai.ConnectRealtime")) && !strings.Contains(blk, "testing.tRunner") && !strings.Contains(blk, "runtime.Stack") {
			out[strings.SplitN(blk, "[", 2)[0]] = true
		}
	}
	return out
}

func r116aiWaitNoNew(t *testing.T, before map[string]bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var left []string
		for g := range r116aiGoroutines() {
			if !before[g] {
				left = append(left, g)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: session goroutines still running: %v", what, left)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func r116within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	ch := make(chan struct{})
	go func() { fn(); close(ch) }()
	select {
	case <-ch:
	case <-time.After(d):
		t.Fatalf("%s blocked: a hang is a failure", what)
	}
}

func TestR116SweepLifecycleRealtimeSession(t *testing.T) {
	instr := "x"
	cfg := &provider.RealtimeSessionConfig{Instructions: &instr}
	connect := func(t *testing.T, ctx context.Context, model provider.Experimental_RealtimeModelV4, conn *r116rtConn) (*RealtimeSession, error) {
		return ConnectRealtime(ctx, model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}, SessionConfig: cfg})
	}
	run := func(name string, fn func(t *testing.T)) {
		t.Run(name, func(t *testing.T) {
			before := r116aiGoroutines()
			fn(t)
			r116aiWaitNoNew(t, before, name)
		})
	}

	run("startup-send-fails", func(t *testing.T) {
		conn := newR116rtConn()
		conn.sendErr = errors.New("write failed")
		var s *RealtimeSession
		var err error
		r116within(t, 3*time.Second, "ConnectRealtime", func() { s, err = connect(t, context.Background(), mockRealtimeModel{}, conn) })
		if err == nil || s != nil {
			t.Fatalf("Connect with a failing startup send = %v, %v", s, err)
		}
		if !conn.isClosed() {
			t.Fatal("connection left open after the startup send failed")
		}
	})

	run("peer-eof-then-everything-fails-fast", func(t *testing.T) {
		conn := newR116rtConn()
		s, err := connect(t, context.Background(), mockRealtimeModel{}, conn)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close() // peer gone
		r116within(t, 3*time.Second, "Read after peer EOF", func() {
			if _, err := s.Read(context.Background()); err == nil {
				t.Error("Read after peer EOF returned nil")
			}
		})
		conn.mu.Lock()
		conn.sendErr = errors.New("broken pipe")
		conn.mu.Unlock()
		r116within(t, 3*time.Second, "Send after peer EOF", func() {
			if err := s.Send(context.Background(), provider.RealtimeClientEvent{Type: "input-audio-append"}); err == nil {
				t.Error("Send on a broken connection returned nil")
			}
		})
		r116within(t, 3*time.Second, "Close x2", func() { _ = s.Close(); _ = s.Close() })
	})

	run("close-during-read", func(t *testing.T) {
		conn := newR116rtConn()
		s, err := connect(t, context.Background(), mockRealtimeModel{}, conn)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := s.Read(context.Background()); done <- err }()
		time.Sleep(30 * time.Millisecond)
		r116within(t, 3*time.Second, "Close", func() { _ = s.Close() })
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Read returned nil after Close")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Read still blocked after Close")
		}
		if !conn.isClosed() {
			t.Fatal("connection open after Close")
		}
		// Send after Close fails or is rejected at once
		r116within(t, 3*time.Second, "Send after Close", func() { _ = s.Send(context.Background(), provider.RealtimeClientEvent{Type: "x"}) })
	})

	run("close-while-send-blocked-and-finalization-stuck", func(t *testing.T) {
		conn := newR116rtConn()
		s, err := connect(t, context.Background(), r116rtModel{finalize: "session-close"}, conn)
		if err != nil {
			t.Fatal(err)
		}
		conn.mu.Lock()
		conn.blockSend = true
		conn.mu.Unlock()
		sendDone := make(chan error, 1)
		go func() {
			sendDone <- s.Send(context.Background(), provider.RealtimeClientEvent{Type: "input-audio-append"})
		}()
		time.Sleep(30 * time.Millisecond)
		r116within(t, 6*time.Second, "Close with a stuck peer", func() { _ = s.Close() })
		select {
		case <-sendDone:
		case <-time.After(3 * time.Second):
			t.Fatal("blocked Send never returned after Close")
		}
		if !conn.isClosed() {
			t.Fatal("connection open after Close")
		}
	})

	run("ctx-cancel-closes-session", func(t *testing.T) {
		conn := newR116rtConn()
		ctx, cancel := context.WithCancel(context.Background())
		s, err := connect(t, ctx, mockRealtimeModel{}, conn)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := s.Read(context.Background()); done <- err }()
		time.Sleep(20 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Read returned nil after the session ctx was cancelled")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Read still blocked after ctx cancel")
		}
		r116within(t, 3*time.Second, "Close", func() { _ = s.Close() })
	})

	run("ctx-cancelled-before-dial", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		conn := newR116rtConn()
		if s, err := connect(t, ctx, mockRealtimeModel{}, conn); err == nil {
			_ = s.Close()
			t.Fatal("Connect with a cancelled ctx succeeded")
		}
		if conn.isClosed() == false && conn.sent != 0 {
			t.Fatal("a cancelled Connect used the connection")
		}
	})

	run("health-check-reply-fails", func(t *testing.T) {
		conn := newR116rtConn()
		s, err := connect(t, context.Background(), mockRealtimeModel{}, conn)
		if err != nil {
			t.Fatal(err)
		}
		conn.mu.Lock()
		conn.sendErr = errors.New("write failed")
		conn.mu.Unlock()
		conn.in <- []byte(`{"type":"ping"}`)
		r116within(t, 3*time.Second, "Read", func() {
			if _, err := s.Read(context.Background()); err == nil {
				t.Error("Read swallowed a failed health-check reply")
			}
		})
		conn.mu.Lock()
		conn.sendErr = nil
		conn.mu.Unlock()
		conn.in <- []byte(`{"type":"server-event"}`)
		r116within(t, 3*time.Second, "next Read", func() {
			ev, err := s.Read(context.Background())
			if err != nil || len(ev) != 1 {
				t.Errorf("next Read after a failed reply = %v, %v", ev, err)
			}
		})
		r116within(t, 3*time.Second, "Close", func() { _ = s.Close() })
	})

	run("concurrent-close", func(t *testing.T) {
		conn := newR116rtConn()
		s, err := connect(t, context.Background(), r116rtModel{finalize: "session-close"}, conn)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _ = s.Close() }()
		}
		r116within(t, 5*time.Second, "concurrent Close", wg.Wait)
		_ = json.Valid
	})
}

// A steering handle must resolve on every exit of the run, also when a caller
// callback panics and the caller recovers it (a server recovering per request).
func TestR116SweepLifecycleSteeringResolvesOnPanic(t *testing.T) {
	newModel := func() *testutil.MockLanguageModel {
		return &testutil.MockLanguageModel{DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "hi", FinishReason: types.FinishReasonStop}, nil
		}}
	}
	cases := map[string]func(o *GenerateTextOptions){
		"OnStart": func(o *GenerateTextOptions) { o.OnStart = func(context.Context, OnStartEvent) { panic("cb") } },
		"OnStepFinish": func(o *GenerateTextOptions) {
			o.OnStepFinish = func(context.Context, types.StepResult, interface{}) { panic("cb") }
		},
		"OnFinish": func(o *GenerateTextOptions) {
			o.OnFinish = func(context.Context, *GenerateTextResult, interface{}) { panic("cb") }
		},
		"PrepareStep": func(o *GenerateTextOptions) {
			o.PrepareStep = func(context.Context, PrepareStepOptions) PrepareStepOptions { panic("cb") }
		},
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			st := NewSteering()
			h := st.Steer("hello")
			opts := GenerateTextOptions{Model: newModel(), Prompt: "p", ExperimentalSteering: st}
			mod(&opts)
			func() {
				defer func() { _ = recover() }()
				_, _ = GenerateText(context.Background(), opts)
			}()
			select {
			case <-h.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("steering handle never resolved after the run exited by a panic")
			}
			// a message sent now is not delivered, at once
			h2 := st.Steer("late")
			select {
			case <-h2.Done():
			case <-time.After(time.Second):
				t.Fatal("a message sent after the panicked run waits forever")
			}
		})
	}
}

// A caller callback that panics inside StreamText's own goroutine must not
// take the process down, and the stream must still end (Err set, Close
// returns, steering handle resolved). Each case runs in a child process so a
// crash is a failure of that case only.
func TestR116SweepLifecycleStreamTextCallbackPanicChild(t *testing.T) {
	name := os.Getenv("R116_STREAM_PANIC_CASE")
	if name == "" {
		t.Skip("child of TestR116SweepLifecycleStreamTextCallbackPanic")
	}
	model := &testutil.MockLanguageModel{DoStreamFunc: func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "a"},
			{Type: provider.ChunkTypeText, Text: "b"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}}
	st := NewSteering()
	h := st.Steer("hello")
	opts := StreamTextOptions{Model: model, Prompt: "p", ExperimentalSteering: st}
	boom := func() { panic("caller callback panic") }
	switch name {
	case "OnChunk":
		opts.OnChunk = func(provider.StreamChunk) { boom() }
	case "OnFinish":
		opts.OnFinish = func(*StreamTextResult) { boom() }
	case "OnStepFinish":
		opts.OnStepFinish = func(context.Context, types.StepResult, interface{}) { boom() }
	case "OnStart":
		opts.OnStart = func(context.Context, OnStartEvent) { boom() }
	case "OnFinishEvent":
		opts.OnFinishEvent = func(context.Context, OnFinishEvent) { boom() }
	case "PrepareStep":
		opts.PrepareStep = func(context.Context, PrepareStepOptions) PrepareStepOptions { boom(); return PrepareStepOptions{} }
	case "OnStepStart":
		opts.OnStepStart = func(context.Context, OnStepStartEvent) { boom() }
	case "OnError", "OnErrorRetry", "OnStepError":
		opts.Model = &testutil.MockLanguageModel{DoStreamFunc: func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStreamWithError(errors.New("provider failed")), nil
		}}
		switch name {
		case "OnError":
			opts.OnError = func(context.Context, error) { boom() }
		case "OnErrorRetry":
			opts.OnErrorRetry = func(context.Context, StreamTextOnErrorRetryEvent) bool { boom(); return false }
		case "OnStepError":
			opts.OnStepError = func(context.Context, OnStepErrorEvent) { boom() }
		}
	}
	var res *StreamTextResult
	var err error
	panicked := false
	func() {
		// PrepareStep runs in the caller's goroutine: its panic reaches the
		// caller, who may recover it.
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		res, err = StreamText(context.Background(), opts)
	}()
	if panicked || err != nil {
		select {
		case <-h.Done():
			fmt.Println("R116-OK start error:", err)
		case <-time.After(2 * time.Second):
			fmt.Println("R116-HANG steering handle never resolved after a start panic")
			os.Exit(4)
		}
		return
	}
	done := make(chan struct{})
	go func() { _ = res.ConsumeStream(); _ = res.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		fmt.Println("R116-HANG stream never ended")
		os.Exit(3)
	}
	select {
	case <-h.Done():
	case <-time.After(2 * time.Second):
		fmt.Println("R116-HANG steering handle never resolved")
		os.Exit(4)
	}
	fmt.Println("R116-OK")
}

func TestR116SweepLifecycleStreamTextCallbackPanic(t *testing.T) {
	for _, name := range []string{"OnChunk", "OnFinish", "OnStepFinish", "OnStart", "OnFinishEvent", "PrepareStep", "OnStepStart", "OnError", "OnErrorRetry", "OnStepError"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116SweepLifecycleStreamTextCallbackPanicChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_STREAM_PANIC_CASE="+name)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R116-OK") {
				tail := string(out)
				if len(tail) > 1500 {
					tail = tail[:1500]
				}
				t.Fatalf("%s: child failed (%v):\n%s", name, err, tail)
			}
		})
	}
}
