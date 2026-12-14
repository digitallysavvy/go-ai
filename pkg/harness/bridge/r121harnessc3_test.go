package bridge

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// lateFaultFrame is a caller-decoded message (ChannelOptions.Decode is public
// API) whose FrameType faults once armed: the SDK must not call it again on a
// goroutine it owns after the frame was accepted (the selective-flush timer, a
// listener registration).
type lateFaultFrame struct {
	armed *atomic.Bool
	fire  func()
}

func (f lateFaultFrame) FrameType() string {
	if f.armed.Load() {
		f.fire()
	}
	return "text-delta"
}

// A frame accepted by the channel keeps its type: a FrameType that faults
// later (the selective flush runs on the timer goroutine) never runs on a
// goroutine of the SDK.
func TestR121harnessC3LateFrameTypeFault(t *testing.T) {
	var cells []faultcell.Cell
	for _, k := range faultcell.Faults {
		k := k
		cells = append(cells, faultcell.Cell{Name: k.Name, Run: func(t *testing.T) {
			var armed atomic.Bool
			conns := newConnector()
			ch := NewChannel(ChannelOptions{
				Connect: conns.connect,
				Decode: func(data []byte) (OutboundMessage, *float64, error) {
					var probe struct{ Type string }
					if err := json.Unmarshal(data, &probe); err != nil {
						return nil, nil, err
					}
					return lateFaultFrame{armed: &armed, fire: k.Fire}, nil, nil
				},
				Reconnect:           testReconnect(),
				KeepAlive:           -1,
				SelectiveFlushGrace: 150 * time.Millisecond,
			})
			defer ch.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := ch.Open(ctx, false); err != nil {
				t.Fatal(err)
			}
			// a listener for another type: the frame stays buffered until the timer sets it aside
			ch.On("finish", func(Event) {})
			conns.current().deliver(map[string]any{"type": "text-delta"})
			deadline := time.Now().Add(10 * time.Second)
			for {
				ch.mu.Lock()
				n := len(ch.buffered)
				ch.mu.Unlock()
				if n == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the frame was never buffered")
				}
				time.Sleep(time.Millisecond)
			}
			armed.Store(true)
			for {
				ch.mu.Lock()
				n := len(ch.bufferedByType["text-delta"])
				ch.mu.Unlock()
				if n == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the selective flush never set the frame aside (the timer goroutine ended early)")
				}
				time.Sleep(time.Millisecond)
			}
		}})
	}
	faultcell.RunAll(t, cells)
}

// FrameType faulting on its first call (the frame is being accepted) becomes
// the channel's error, exactly once, like a Decode fault.
func TestR121harnessC3FrameTypeFaultOnAccept(t *testing.T) {
	var cells []faultcell.Cell
	for _, k := range faultcell.Faults {
		k := k
		cells = append(cells, faultcell.Cell{Name: k.Name, Run: func(t *testing.T) {
			var armed atomic.Bool
			armed.Store(true)
			conns := newConnector()
			reports := make(chan *harness.ErrorPart, 4)
			ch := NewChannel(ChannelOptions{
				Connect: conns.connect,
				Decode: func([]byte) (OutboundMessage, *float64, error) {
					return lateFaultFrame{armed: &armed, fire: k.Fire}, nil, nil
				},
				Reconnect:     testReconnect(),
				KeepAlive:     -1,
				OnBridgeError: func(p *harness.ErrorPart) { reports <- p },
			})
			defer ch.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := ch.Open(ctx, false); err != nil {
				t.Fatal(err)
			}
			conns.current().deliver(map[string]any{"type": "x"})
			select {
			case <-reports:
			case <-time.After(10 * time.Second):
				t.Fatal("the fault was not reported")
			}
			select {
			case p := <-reports:
				t.Fatalf("reported twice: %v", p.Error)
			case <-time.After(100 * time.Millisecond):
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
