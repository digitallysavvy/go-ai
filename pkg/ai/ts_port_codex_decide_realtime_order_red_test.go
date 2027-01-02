//go:build tsportred

package ai

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Still tagged after the core-14 merge: with the send order fix the second
// Send waits on the session lock while the first codec runs, and a goroutine
// blocked on a sync.Mutex is not durably blocked for synctest, so the
// synctest.Wait below never returns and the test hangs (it does not fail).
// The TS case is covered by TestRealtimeSessionConcurrentSendsKeepCallOrder.

type codexDecideAsyncRealtimeCodec struct {
	mockRealtimeModel
	ctx        context.Context
	first      chan struct{}
	release    chan struct{}
	serialized atomic.Int32
}

func (m *codexDecideAsyncRealtimeCodec) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	m.serialized.Add(1)
	if event.Type == "input-audio-mute" {
		close(m.first)
		select {
		case <-m.release:
			return json.RawMessage(`{"first":true}`), nil
		case <-m.ctx.Done():
			return nil, m.ctx.Err()
		}
	}
	return json.RawMessage(`{"second":true}`), nil
}

// Second port of the TS case packages/ai/src/realtime/realtime-event-channel.test.ts :: RealtimeEventChannel > serializes outgoing asynchronous codecs without reordering commands
// (its directive is on TestRealtimeSessionConcurrentSendsKeepCallOrder, core-14).
func TestCodexDecideRealtimeSerializedCodecOrdering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		model := &codexDecideAsyncRealtimeCodec{ctx: ctx, first: make(chan struct{}), release: make(chan struct{})}
		conn := &mockRealtimeConn{}
		session, err := ConnectRealtime(ctx, model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = session.Close() }()
		done := make(chan error, 2)
		go func() { done <- session.Send(ctx, provider.RealtimeClientEvent{Type: "input-audio-mute"}) }()
		select {
		case <-model.first:
		case <-ctx.Done():
			t.Fatal("first codec did not start")
		}
		go func() { done <- session.Send(ctx, provider.RealtimeClientEvent{Type: "input-audio-unmute"}) }()
		synctest.Wait()
		codexDecideEqual(t, "codecs started while first was pending", model.serialized.Load(), int32(1))
		conn.mu.Lock()
		codexDecideEqual(t, "frames sent while first was pending", len(conn.sent), 0)
		conn.mu.Unlock()
		close(model.release)
		for range 2 {
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-ctx.Done():
				t.Fatal("send did not settle")
			}
		}
		conn.mu.Lock()
		defer conn.mu.Unlock()
		codexDecideEqual(t, "sent frames", conn.sent, [][]byte{[]byte(`{"first":true}`), []byte(`{"second":true}`)})
	})
}
