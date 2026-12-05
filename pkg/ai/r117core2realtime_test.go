package ai

// Round 117 core2: a caller's realtime model serializer and connection run
// on SDK goroutines (the ctx watcher's Close, the finalisation event's
// Send). Each kind of failure there must not end the process or leave Close
// waiting. Child process per cell.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r117c2RtModel struct {
	r116rtModel
	armed *atomic.Bool
	where string
	kind  string
}

func (m r117c2RtModel) SerializeClientEvent(e provider.RealtimeClientEvent) (json.RawMessage, error) {
	if m.armed.Load() && m.where == "serialize" {
		if err := r117c2Raise(m.kind); err != nil {
			return nil, err
		}
	}
	return m.r116rtModel.SerializeClientEvent(e)
}

type r117c2RtConn struct {
	*r116rtConn
	armed *atomic.Bool
	where string
	kind  string
}

func (c r117c2RtConn) Send(ctx context.Context, b []byte) error {
	if c.armed.Load() && c.where == "connsend" {
		if err := r117c2Raise(c.kind); err != nil {
			return err
		}
	}
	return c.r116rtConn.Send(ctx, b)
}

func (c r117c2RtConn) Close() error {
	if c.armed.Load() && c.where == "connclose" {
		_ = c.r116rtConn.Close()
		if err := r117c2Raise(c.kind); err != nil {
			return err
		}
	}
	return c.r116rtConn.Close()
}

func TestR117core2RealtimeChild(t *testing.T) {
	c := os.Getenv("R117C2_RT")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	where, kind, trigger := p[0], p[1], p[2]
	armed := &atomic.Bool{}
	conn := r117c2RtConn{newR116rtConn(), armed, where, kind}
	model := r117c2RtModel{r116rtModel{finalize: "session-close"}, armed, where, kind}
	instr := "x"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := ConnectRealtime(ctx, model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}, SessionConfig: &provider.RealtimeSessionConfig{Instructions: &instr}})
	if err != nil {
		t.Fatal(err)
	}
	armed.Store(true)
	done := make(chan struct{})
	switch trigger {
	case "close":
		go func() {
			defer close(done)
			defer func() { _ = recover() }() // a panic on the caller's own goroutine is the caller's
			_ = s.Close()
		}()
	case "ctxcancel":
		cancel()
		go func() {
			// the watcher closes the session: wait for the session to end
			select {
			case <-s.done:
			case <-time.After(5 * time.Second):
			}
			close(done)
		}()
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		fmt.Println("R117-RESULT hang")
		return
	}
	time.Sleep(200 * time.Millisecond) // let the watcher finish its Close
	fmt.Println("R117-RESULT ok")
}

func TestR117core2Realtime(t *testing.T) {
	if os.Getenv("R117C2_RT") != "" {
		t.Skip("child")
	}
	for _, where := range []string{"serialize", "connsend", "connclose"} {
		for _, kind := range r117c2Kinds {
			for _, trigger := range []string{"close", "ctxcancel"} {
				where, kind, trigger := where, kind, trigger
				t.Run(where+"/"+kind+"/"+trigger, func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR117core2RealtimeChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R117C2_RT="+where+"|"+kind+"|"+trigger)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					if err != nil || !strings.Contains(out, "R117-RESULT ok") {
						if len(out) > 900 {
							out = out[:900]
						}
						t.Fatalf("the process ended or hung (%v):\n%s", err, out)
					}
				})
			}
		}
	}
}
