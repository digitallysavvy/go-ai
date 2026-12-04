package ai

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// The default realtime transport on a peer that stopped reading: a Send is
// blocked in the kernel; the caller's ctx frees the caller, and Close then
// must not wait behind the stuck write (a plain Close takes the frame write
// lock that write holds). Next-side: Receive returns once the conn is closed.
func TestR111wscloseRealtimeConnCloseBehindBlockedSend(t *testing.T) {
	goSnap := gosnap.Take()
	srv := wstest.Deaf(t)
	w := wstest.Watch(t)
	conn, err := WebSocketRealtimeDialer{}.Dial(context.Background(), provider.WebSocketConfig{URL: "ws" + strings.TrimPrefix(srv.URL, "http")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	sent := make(chan error, 1)
	go func() { sent <- conn.Send(ctx, make([]byte, wstest.BigWrite+(1<<20))) }()
	recv := make(chan error, 1)
	go func() { _, err := conn.Receive(context.Background()); recv <- err }()
	w.WaitBlocked(t)
	cancel()
	if err := <-sent; err == nil {
		t.Fatal("Send returned nil with the write blocked")
	}
	wstest.Within(t, "Close behind the blocked write", func() { _ = conn.Close() })
	wstest.Within(t, "Receive after Close", func() { <-recv })
	srv.Close()
	wstest.SettledSince(t, goSnap)
}

type r111wscloseModel struct {
	provider.Experimental_RealtimeModelV4
}

func (r111wscloseModel) SerializeClientEvent(e provider.RealtimeClientEvent) (json.RawMessage, error) {
	return json.RawMessage(`{"type":"` + e.Type + `"}`), nil
}

// A user Send with a context that never ends holds the session's send lock
// while its write is blocked: Session.Close (finalization event, then close)
// must still return.
func TestR111wscloseRealtimeSessionCloseBehindBlockedSend(t *testing.T) {
	goSnap := gosnap.Take()
	srv := wstest.Deaf(t)
	w := wstest.Watch(t)
	conn, err := WebSocketRealtimeDialer{}.Dial(context.Background(), provider.WebSocketConfig{URL: "ws" + strings.TrimPrefix(srv.URL, "http")})
	if err != nil {
		t.Fatal(err)
	}
	s := &RealtimeSession{model: r111wscloseModel{}, conn: conn, done: make(chan struct{}), lifecycle: provider.RealtimeLifecycle{FinalizationEventType: "session-close"}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// The model serializes to a tiny event; the stuck write comes from the
		// conn directly, holding the same send semaphore.
		_ = conn.Send(context.Background(), make([]byte, wstest.BigWrite+(1<<20)))
	}()
	w.WaitBlocked(t)
	wstest.Within(t, "RealtimeSession.Close behind the blocked write", func() { _ = s.Close() })
	wg.Wait()
	srv.Close()
	wstest.SettledSince(t, goSnap)
}
