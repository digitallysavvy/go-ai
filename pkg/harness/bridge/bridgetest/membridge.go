package bridgetest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// MemBridge is an in-memory fake bridge for lifecycle tests: no sockets, no
// timers. The test decides when a frame is emitted, when the connection
// drops, and which host frames fail to send. Connect is a bridge.ConnectFunc.
type MemBridge struct {
	mu       sync.Mutex
	cur      *memConn
	refuse   error
	sendFail func(frameType string) error
	sent     []string
	sentBody []map[string]any
	seq      float64
	notify   chan struct{}
	stamp    bool
	onFrame  func(frameType string)
}

// OnHostFrame installs a hook called for each host-to-bridge frame (the frame
// type) before the frame counts as sent (Sent, SentCount, WaitSent). A bridge
// dialect uses it to react the way the real bridge does, e.g. to drop the
// connection after a `stop` or `destroy` frame or to emit the finish of an
// aborted turn. A test that waits for the frame therefore sees the dialect's
// reaction already emitted, and a frame it emits next comes after it. The hook
// runs inside the host's Send: it must not block on the host. Unlike
// FailSends it is not replaced by the cells.
func (m *MemBridge) OnHostFrame(fn func(frameType string)) {
	m.mu.Lock()
	m.onFrame = fn
	m.mu.Unlock()
}

// StampStartID makes Emit tag each frame with the startId of the latest start
// frame the host wrote, like the claude-code bridge does.
func (m *MemBridge) StampStartID(on bool) {
	m.mu.Lock()
	m.stamp = on
	m.mu.Unlock()
}

// NewMemBridge returns a fake bridge with no connection yet.
func NewMemBridge() *MemBridge { return &MemBridge{notify: make(chan struct{}, 1)} }

type memConn struct {
	in     chan []byte
	closed chan struct{}
	once   sync.Once
	mb     *MemBridge
	err    *bridge.CloseError
	errMu  sync.Mutex
}

// Connect implements bridge.ConnectFunc.
func (m *MemBridge) Connect(context.Context) (bridge.Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refuse != nil {
		return nil, m.refuse
	}
	c := &memConn{in: make(chan []byte, 1024), closed: make(chan struct{}), mb: m}
	m.cur = c
	return c, nil
}

// RefuseConnections makes every later Connect fail with err (nil restores).
func (m *MemBridge) RefuseConnections(err error) {
	m.mu.Lock()
	m.refuse = err
	m.mu.Unlock()
}

// FailSends installs a hook consulted for every host-to-bridge frame by type;
// a non-nil result is returned from the connection's Send. Nil removes it.
func (m *MemBridge) FailSends(fn func(frameType string) error) {
	m.mu.Lock()
	m.sendFail = fn
	m.mu.Unlock()
}

// Emit delivers one bridge-to-host frame (seq is assigned).
func (m *MemBridge) Emit(frame map[string]any) {
	m.mu.Lock()
	m.seq++
	f := map[string]any{"seq": m.seq}
	for k, v := range frame {
		f[k] = v
	}
	if m.stamp {
		for i := len(m.sent) - 1; i >= 0; i-- {
			if m.sent[i] == "start" {
				if id, ok := m.sentBody[i]["startId"]; ok {
					f["startId"] = id
				}
				break
			}
		}
	}
	c := m.cur
	m.mu.Unlock()
	data, err := jsonstr.StdMarshal(f)
	if err != nil || c == nil {
		return
	}
	select {
	case c.in <- data:
	case <-c.closed:
	}
}

// EmitRaw delivers raw bytes as one inbound frame (malformed-frame cells).
func (m *MemBridge) EmitRaw(data []byte) {
	m.mu.Lock()
	c := m.cur
	m.mu.Unlock()
	if c == nil {
		return
	}
	select {
	case c.in <- data:
	case <-c.closed:
	}
}

// Drop ends the current connection as an abrupt socket failure.
func (m *MemBridge) Drop(code int, reason string) {
	m.mu.Lock()
	c := m.cur
	m.mu.Unlock()
	if c == nil {
		return
	}
	c.errMu.Lock()
	c.err = &bridge.CloseError{Code: code, Reason: reason}
	c.errMu.Unlock()
	_ = c.Close()
}

// Sent returns the frame types the host has written, in order.
func (m *MemBridge) Sent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.sent...)
}

// SentCount counts written frames of one type.
func (m *MemBridge) SentCount(frameType string) int {
	n := 0
	for _, t := range m.Sent() {
		if t == frameType {
			n++
		}
	}
	return n
}

// WaitSent blocks until at least n frames of frameType were written or d
// passes; it reports whether they were.
func (m *MemBridge) WaitSent(frameType string, n int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if m.SentCount(frameType) >= n {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-m.notify:
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (c *memConn) Receive() ([]byte, error) {
	select {
	case d := <-c.in:
		return d, nil
	default:
	}
	select {
	case d := <-c.in:
		return d, nil
	case <-c.closed:
		c.errMu.Lock()
		e := c.err
		c.errMu.Unlock()
		if e != nil {
			return nil, e
		}
		return nil, &bridge.CloseError{Code: 1000}
	}
}

func (c *memConn) Send(data []byte) error {
	var probe struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &probe)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	c.mb.mu.Lock()
	fail := c.mb.sendFail
	c.mb.mu.Unlock()
	select {
	case <-c.closed:
		return errors.New("memconn: closed")
	default:
	}
	if fail != nil {
		if err := fail(probe.Type); err != nil {
			return err
		}
	}
	c.mb.mu.Lock()
	onFrame := c.mb.onFrame
	c.mb.mu.Unlock()
	if onFrame != nil {
		onFrame(probe.Type)
	}
	c.mb.mu.Lock()
	c.mb.sent = append(c.mb.sent, probe.Type)
	c.mb.sentBody = append(c.mb.sentBody, body)
	c.mb.mu.Unlock()
	select {
	case c.mb.notify <- struct{}{}:
	default:
	}
	return nil
}

func (c *memConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// LastSeq is the seq of the last frame Emit assigned.
func (m *MemBridge) LastSeq() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq
}
