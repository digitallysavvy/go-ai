package bridge_test

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// r120mharnessIsPanics is a context cause whose own Is method (caller code that
// errors.Is runs while the connect function derives the abort reason) panics.
type r120mharnessIsPanics struct{}

func (r120mharnessIsPanics) Error() string        { return "r120 cause" }
func (r120mharnessIsPanics) Is(target error) bool { panic("r120 Is boom") }

// r120mharnessIsGoexit ends the goroutine that asks it.
type r120mharnessIsGoexit struct{}

func (r120mharnessIsGoexit) Error() string        { return "r120 cause" }
func (r120mharnessIsGoexit) Is(target error) bool { runtime.Goexit(); return false }

// Round 120 (typed scan key NewBridgeConnectFunc.lit:cancel / abortError:errors.Is):
// the abort reason of StartContext is derived on a goroutine the SDK starts and
// walks the caller's cause with errors.Is. A cause whose Is panics or ends the
// goroutine must neither end the process nor leave the connect running: the
// connect is aborted with the default reason.
func TestR120mharnessStartContextCauseWithFaultingIs(t *testing.T) {
	for name, cause := range map[string]error{"panic": r120mharnessIsPanics{}, "goexit": r120mharnessIsGoexit{}} {
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			startCtx, cancel := context.WithCancelCause(context.Background())
			cancel(cause)
			connect := bridge.NewBridgeConnectFunc(closedEndpoint(t), bridge.BridgeConnectOptions{
				Name: "test bridge", OpenRetryTimeout: 1 << 62, StartContext: startCtx,
			})
			_, err := connect(bridge.WithConnectReason(r114integHangNet(t), bridge.ConnectReasonOpen))
			if err == nil || !strings.Contains(err.Error(), "WebSocket connection aborted") {
				t.Fatalf("err = %v, want the default abort reason", err)
			}
			snap.Settled(t)
		})
	}
}

type r120mharnessReader struct {
	chunks []string
	fault  string // "", "panic", "goexit": raised after the chunks
}

func (r *r120mharnessReader) Read(p []byte) (int, error) {
	if len(r.chunks) > 0 {
		n := copy(p, r.chunks[0])
		r.chunks = r.chunks[1:]
		return n, nil
	}
	switch r.fault {
	case "panic":
		panic("r120 read boom")
	case "goexit":
		runtime.Goexit()
	}
	return 0, io.EOF
}

// Round 120 (DrainBridgeProcessStream was unguarded: a Read of the caller's
// reader that panicked ended the process): the drain ends, its channel closes,
// and the fault is on stderr.
func TestR120mharnessDrainStreamFaultingReader(t *testing.T) {
	for _, fault := range []string{"panic", "goexit", ""} {
		t.Run("fault="+fault, func(t *testing.T) {
			snap := gosnap.Take()
			done := bridge.DrainBridgeProcessStream(&r120mharnessReader{chunks: []string{"a\n", "b\n"}, fault: fault})
			testwait.Recv(t, done)
			snap.Settled(t)
		})
	}
}

// ForwardBridgeProcessStream: the sink is caller code; a Goexit or panic of one
// line's call must not stop the forwarding (the bridge would block on a full
// pipe): every other line still reaches the sink, in order, and the channel
// closes. A faulting reader ends the forwarding and closes the channel.
func TestR120mharnessForwardStreamFaultingSinkAndReader(t *testing.T) {
	for _, sinkFault := range []string{"", "panic", "goexit"} {
		for _, readFault := range []string{"", "panic", "goexit"} {
			t.Run("sink="+sinkFault+"/reader="+readFault, func(t *testing.T) {
				snap := gosnap.Take()
				var mu sync.Mutex
				var got []string
				first := true
				done := bridge.ForwardBridgeProcessStream(&r120mharnessReader{chunks: []string{"one\n", "two\n", "three\n"}, fault: readFault}, bridge.ForwardOptions{
					StreamName: "stdout", Source: "r120",
					Tail: bridge.NewLineTail(10),
					Write: func(line string) {
						mu.Lock()
						got = append(got, strings.TrimSpace(line))
						isFirst := first
						first = false
						mu.Unlock()
						if isFirst {
							switch sinkFault {
							case "panic":
								panic("r120 sink boom")
							case "goexit":
								runtime.Goexit()
							}
						}
					},
				})
				testwait.Recv(t, done)
				mu.Lock()
				defer mu.Unlock()
				if len(got) != 3 {
					t.Fatalf("sink saw %v, want all three lines even when the first call faulted", got)
				}
				snap.Settled(t)
			})
		}
	}
}
