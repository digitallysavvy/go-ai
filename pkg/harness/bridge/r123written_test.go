package bridge

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// OnWritten reports the connection a frame was written to exactly, even when the
// sender is held after the write (before OnSent) while the leg drops, the channel
// reconnects and its handlers run: the facts a reconnect handler needs are
// recorded under the send lock, not by a callback that runs afterwards.
func TestR123OnWrittenIsExactAcrossAReconnect(t *testing.T) {
	c := newConnector()
	ch := newTestChannel(t, c, nil)
	mustOpen(t, ch)
	handlersRan := make(chan struct{})
	ch.OnReconnect(func() { close(handlersRan) })
	held := make(chan struct{})
	release := make(chan struct{})
	chanseam.AfterWrite.Set(func() { close(held); testwait.Recv(t, release) })
	t.Cleanup(func() { chanseam.AfterWrite.Clear() })
	var info chanseam.WriteInfo
	var onSent bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ch.SendWithOptions(ResumeCommand{LastSeenEventID: 1}, SendOptions{
			onWritten: func(w chanseam.WriteInfo) { info = w },
			OnSent:    func() { onSent = true },
		})
	}()
	testwait.Wait(t, held)
	c.current().drop() // the leg drops while the sender is held after its write
	testwait.Wait(t, handlersRan)
	if got := ch.connectionGeneration(); got != 2 {
		t.Fatalf("generation = %d, want 2 after the reconnect", got)
	}
	close(release)
	testwait.Wait(t, done)
	if info.Queued || info.Generation != 1 || !onSent {
		t.Fatalf("OnWritten = %+v (OnSent %v): the frame went to generation 1", info, onSent)
	}
}

// A frame sent while disconnected is reported queued, then written to the new
// generation when the reconnect flushes it.
func TestR123OnWrittenQueuedThenFlushed(t *testing.T) {
	c := newConnector()
	gate := make(chan struct{})
	attempt := make(chan struct{}, 1)
	var legs int
	ch := NewChannel(ChannelOptions{
		Connect: func(ctx context.Context) (Conn, error) {
			legs++
			if legs == 2 {
				testwait.Wait(t, gate)
			}
			return c.connect(ctx)
		},
		Decode:    decodeFake,
		Reconnect: testReconnect(),
		KeepAlive: -1,
		OnDebug: func(e ChannelDebugEvent) {
			if e.Event == DebugReconnectAttempt {
				select {
				case attempt <- struct{}{}:
				default:
				}
			}
		},
	})
	t.Cleanup(ch.Close)
	mustOpen(t, ch)
	c.current().drop()
	testwait.Wait(t, attempt) // disconnected: the reconnect is waiting for its connection
	var mu sync.Mutex
	var infos []chanseam.WriteInfo
	flushed := make(chan struct{})
	_ = ch.SendWithOptions(ResumeCommand{LastSeenEventID: 2}, SendOptions{onWritten: func(w chanseam.WriteInfo) {
		mu.Lock()
		infos = append(infos, w)
		mu.Unlock()
		if !w.Queued {
			close(flushed)
		}
	}})
	close(gate)
	testwait.Wait(t, flushed)
	mu.Lock()
	defer mu.Unlock()
	if len(infos) != 2 || !infos[0].Queued || infos[1].Queued || infos[1].Generation != 2 {
		t.Fatalf("infos = %+v", infos)
	}
}
