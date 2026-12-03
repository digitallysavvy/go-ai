package ai

// Round 116 lifecycle sweep 3 (helper P1), part e: xNetWebSocketConn (the
// default realtime transport): its pending read and the send semaphore across
// the peer's exits (close frame, dropped socket, malformed frame, partial
// frame) and the caller's (ctx cancel, Close, Close racing a frame).

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

func r116sl3Dial(t *testing.T, srv *wstest.Server) RealtimeWebSocketConn {
	t.Helper()
	conn, err := WebSocketRealtimeDialer{}.Dial(context.Background(), provider.WebSocketConfig{URL: "ws" + strings.TrimPrefix(srv.URL, "http")})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

type r116sl3RecvRes struct {
	data []byte
	err  error
}

func r116sl3RecvAsync(ctx context.Context, c RealtimeWebSocketConn) <-chan r116sl3RecvRes {
	out := make(chan r116sl3RecvRes, 1)
	go func() { d, err := c.Receive(ctx); out <- r116sl3RecvRes{d, err} }()
	return out
}

func r116sl3RecvWait(t *testing.T, what string, ch <-chan r116sl3RecvRes) r116sl3RecvRes {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(wstest.Bound):
		t.Fatalf("%s: Receive stayed blocked", what)
		return r116sl3RecvRes{}
	}
}

func TestR116SweepLifecycle3XNetWebSocketConn(t *testing.T) {
	closeFrame := []byte{0x88, 0x00}
	// The peer's exit, delivered while a Receive is waiting (or not yet
	// started: both orders are valid).
	peerEvents := map[string]func(*wstest.Server){
		"close-frame":   func(s *wstest.Server) { s.SendRaw(closeFrame) },
		"drop":          func(s *wstest.Server) { s.Close() },
		"bad-opcode":    func(s *wstest.Server) { s.SendRaw([]byte{0x83, 0x00}) },
		"partial-frame": func(s *wstest.Server) { s.SendRaw([]byte{0x81, 0x05, 'a'}); s.Close() },
		"frame-then-close": func(s *wstest.Server) {
			s.Send("last")
			s.SendRaw(closeFrame)
		},
		"frame-then-drop": func(s *wstest.Server) { s.Send("last"); s.Close() },
	}
	for name, ev := range peerEvents {
		for _, moment := range []string{"receive-blocked", "pending-after-ctx-cancel", "idle"} {
			name, ev, moment := name, ev, moment
			t.Run(name+"/"+moment, func(t *testing.T) {
				base := runtime.NumGoroutine()
				srv := wstest.Silent(t)
				conn := r116sl3Dial(t, srv)
				var first <-chan r116sl3RecvRes
				switch moment {
				case "receive-blocked":
					first = r116sl3RecvAsync(context.Background(), conn)
				case "pending-after-ctx-cancel":
					// a Receive whose ctx ends first leaves its read pending
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					if _, err := conn.Receive(ctx); !errors.Is(err, context.Canceled) {
						t.Fatalf("Receive with a cancelled ctx = %v", err)
					}
					first = r116sl3RecvAsync(context.Background(), conn)
				}
				ev(srv)
				var got []string
				var last error
				if first != nil {
					r := r116sl3RecvWait(t, "first Receive", first)
					if r.err == nil {
						got = append(got, string(r.data))
					}
					last = r.err
				}
				for i := 0; i < 4 && last == nil; i++ {
					r := r116sl3RecvWait(t, "Receive", r116sl3RecvAsync(context.Background(), conn))
					if r.err == nil {
						got = append(got, string(r.data))
					}
					last = r.err
				}
				if last == nil {
					t.Fatalf("the peer's exit was never reported (frames %v)", got)
				}
				switch name {
				case "close-frame", "frame-then-close":
					if !errors.Is(last, io.EOF) {
						t.Errorf("a clean close = %v, want io.EOF", last)
					}
				case "bad-opcode":
					if errors.Is(last, io.EOF) {
						t.Errorf("a malformed frame ended as a clean EOF")
					}
				}
				if strings.HasPrefix(name, "frame-then") && (len(got) != 1 || got[0] != "last") {
					t.Errorf("the frame sent before the exit was lost: %v", got)
				}
				// The end is sticky and immediate.
				for i := 0; i < 2; i++ {
					r := r116sl3RecvWait(t, "Receive after the end", r116sl3RecvAsync(context.Background(), conn))
					if r.err == nil {
						t.Errorf("Receive after the end returned %q", r.data)
					}
				}
				// Send after the peer is gone fails or completes, never hangs.
				wstest.Within(t, "Send", func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = conn.Send(ctx, []byte("x"))
				})
				wstest.Within(t, "Close", func() { _ = conn.Close(); _ = conn.Close() })
				if err := conn.Send(context.Background(), []byte("x")); err == nil {
					t.Errorf("Send after Close succeeded")
				}
				if r := r116sl3RecvWait(t, "Receive after Close", r116sl3RecvAsync(context.Background(), conn)); r.err == nil {
					t.Errorf("Receive after Close returned data")
				}
				srv.Close()
				wstest.Settled(t, base)
			})
		}
	}
}

func TestR116SweepLifecycle3XNetWebSocketConnClose(t *testing.T) {
	for _, state := range []string{"idle", "receive-blocked", "pending-read", "after-frame", "frame-racing-close", "concurrent-closes"} {
		state := state
		t.Run(state, func(t *testing.T) {
			base := runtime.NumGoroutine()
			srv := wstest.Silent(t)
			conn := r116sl3Dial(t, srv)
			var recv <-chan r116sl3RecvRes
			switch state {
			case "receive-blocked":
				recv = r116sl3RecvAsync(context.Background(), conn)
			case "pending-read":
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_, _ = conn.Receive(ctx)
			case "after-frame":
				srv.Send("one")
				if r := r116sl3RecvWait(t, "frame", r116sl3RecvAsync(context.Background(), conn)); r.err != nil || string(r.data) != "one" {
					t.Fatalf("frame = %+v", r)
				}
				recv = r116sl3RecvAsync(context.Background(), conn)
			case "frame-racing-close":
				recv = r116sl3RecvAsync(context.Background(), conn)
				go srv.Send("racing")
			}
			if state == "concurrent-closes" {
				done := make(chan struct{}, 4)
				for i := 0; i < 4; i++ {
					go func() { _ = conn.Close(); done <- struct{}{} }()
				}
				wstest.Within(t, "concurrent Close", func() {
					for i := 0; i < 4; i++ {
						<-done
					}
				})
			} else {
				wstest.Within(t, "Close", func() { _ = conn.Close() })
			}
			if recv != nil {
				r := r116sl3RecvWait(t, "Receive racing Close", recv)
				if state != "frame-racing-close" && r.err == nil {
					t.Errorf("Receive cut by Close returned data %q", r.data)
				}
			}
			wstest.Within(t, "second Close", func() { _ = conn.Close() })
			srv.Close()
			wstest.Settled(t, base)
		})
	}
	t.Run("ctx-cancel-keeps-the-frame-for-the-next-receive", func(t *testing.T) {
		base := runtime.NumGoroutine()
		srv := wstest.Silent(t)
		conn := r116sl3Dial(t, srv)
		for i := 0; i < 3; i++ {
			ctx, cancel := context.WithCancel(context.Background())
			recv := r116sl3RecvAsync(ctx, conn)
			cancel()
			if r := r116sl3RecvWait(t, "cancelled Receive", recv); !errors.Is(r.err, context.Canceled) {
				t.Fatalf("cancelled Receive = %+v", r)
			}
		}
		srv.Send("kept")
		if r := r116sl3RecvWait(t, "next", r116sl3RecvAsync(context.Background(), conn)); r.err != nil || string(r.data) != "kept" {
			t.Fatalf("frame after cancelled waits = %+v", r)
		}
		_ = conn.Close()
		srv.Close()
		wstest.Settled(t, base)
	})
	t.Run("send-binary-ctx-and-close", func(t *testing.T) {
		base := runtime.NumGoroutine()
		srv := wstest.Silent(t)
		conn := r116sl3Dial(t, srv)
		bc, ok := conn.(RealtimeBinaryConn)
		if !ok {
			t.Skip("no binary support")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = bc.SendBinary(ctx, []byte{1}) // either outcome, never a hang
		if err := bc.SendBinary(context.Background(), []byte{2}); err != nil {
			t.Fatalf("SendBinary after a cancelled one = %v", err)
		}
		_ = conn.Close()
		if err := bc.SendBinary(context.Background(), []byte{3}); err == nil {
			t.Error("SendBinary after Close succeeded")
		}
		srv.Close()
		wstest.Settled(t, base)
	})
}
