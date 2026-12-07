package bridge

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 118 harness: the caller's SandboxProcess / SandboxSession / reader the
// bridge helpers use on goroutines they start (WaitForBridgeReady's stdout
// reader and metadata read, ForwardBridgeProcessStream's reader and sink,
// processExitCode's Wait): fault kind x entry point, in a child process.

type r118faultReader struct{ do func() }

func (r r118faultReader) Read([]byte) (int, error) { r.do(); return 0, io.EOF }

// r118faultProc: Stdout / Wait / ExitCode / Kill of the caller's process.
type r118faultProc struct {
	providerutils.SandboxProcess // nil: any other method panics
	target                       string
	do                           func()
}

func (p r118faultProc) Stdout() io.Reader {
	if p.target == "Stdout" {
		p.do()
	}
	if p.target == "Read" {
		return r118faultReader{p.do}
	}
	return strings.NewReader("")
}
func (p r118faultProc) Wait() (providerutils.SandboxProcessResult, error) {
	if p.target == "Wait" {
		p.do()
	}
	return providerutils.SandboxProcessResult{}, nil
}
func (p r118faultProc) ExitCode() (int, bool) { return 0, false }
func (p r118faultProc) Kill() error           { return nil }

// r118faultSandbox: every method panics or ends the goroutine (nil embedded
// interface plus the fault on the file read used by the metadata poll).
type r118faultSandbox struct {
	providerutils.SandboxSession
}

func r118HelpersCell(t *testing.T, target string, f r118Fault) {
	t.Helper()
	snap := gosnap.Take()
	ctx, cancel := context.WithTimeout(context.Background(), r118Net)
	defer cancel()
	switch target {
	case "ready/Stdout", "ready/Read":
		_, err := WaitForBridgeReady(ctx, WaitForBridgeReadyOptions{
			Proc:    r118faultProc{target: strings.TrimPrefix(target, "ready/"), do: f.do},
			Sandbox: r118faultSandbox{}, BridgeStateDir: "/s", BridgeType: "x", Timeout: r118Net, PollInterval: time.Millisecond,
		})
		if err == nil || ctx.Err() != nil {
			t.Fatalf("%s/%s: want an error before the net, got %v (ctx %v)", target, f.name, err, ctx.Err())
		}
	case "ready/Sandbox":
		// the stdout never delivers; the metadata read (the caller's sandbox) faults on every poll
		short, c2 := context.WithTimeout(ctx, 300*time.Millisecond) // the wait ends by its own context: a fault is "no port yet"
		defer c2()
		pr, pw := io.Pipe()
		defer pw.Close() //nolint:errcheck
		_, err := WaitForBridgeReady(short, WaitForBridgeReadyOptions{
			Proc:    r118blockProc{r: pr},
			Sandbox: r118faultSandbox{}, BridgeStateDir: "/s", BridgeType: "x", Timeout: r118Net, PollInterval: time.Millisecond,
		})
		if err == nil {
			t.Fatalf("%s/%s: no error", target, f.name)
		}
		_ = pw.Close() // lets the stdout reader end before the leak check
	case "forward/Read":
		select {
		case <-ForwardBridgeProcessStream(r118faultReader{f.do}, ForwardOptions{StreamName: "stdout", Write: func(string) {}}):
		case <-time.After(r118Net):
			t.Fatalf("%s/%s: HANG: done never closed", target, f.name)
		}
	case "forward/Write":
		select {
		case <-ForwardBridgeProcessStream(strings.NewReader("a\nb\n"), ForwardOptions{StreamName: "stdout", Write: func(string) { f.do() }}):
		case <-time.After(r118Net):
			t.Fatalf("%s/%s: HANG: done never closed", target, f.name)
		}
	case "exitcode/Wait":
		done := make(chan struct{})
		go func() { processExitCode(r118faultProc{target: "Wait", do: f.do}, time.Second); close(done) }()
		select {
		case <-done:
		case <-time.After(r118Net):
			t.Fatalf("%s/%s: HANG", target, f.name)
		}
	}
	snap.Settled(t)
}

// r118blockProc: stdout never delivers (a reader that blocks until the test ends is not needed: nil stdout is "eof"; use an io.Pipe).
type r118blockProc struct {
	providerutils.SandboxProcess
	r io.Reader
}

func (p r118blockProc) Stdout() io.Reader { return p.r }
func (r118blockProc) Kill() error         { return nil }

func TestR118bridgeHelperFaultMatrixChild(t *testing.T) {
	if os.Getenv("R118_CHILD") == "" {
		t.Skip("child")
	}
	n := 0
	for _, target := range []string{"ready/Stdout", "ready/Read", "ready/Sandbox", "forward/Read", "forward/Write", "exitcode/Wait"} {
		for _, f := range r118Faults {
			n++
			r118HelpersCell(t, target, f)
			if t.Failed() {
				return
			}
		}
	}
	fmt.Println("R118_CELLS", n)
}

func TestR118bridgeHelperFaultMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("child process")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestR118bridgeHelperFaultMatrixChild$", "-test.v")
	cmd.Env = append(os.Environ(), "R118_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 3000 {
			tail = tail[len(tail)-3000:]
		}
		t.Fatalf("the child process did not survive / a cell failed (%v):\n%s", err, tail)
	}
	t.Logf("%s", strings.TrimSpace(string(out[strings.Index(string(out), "R118_CELLS"):])))
}

// Delivery (was ForwardEmit, removed in round 119): an Emit that panics or ends its goroutine is reported once
// through the channel's error route and the caller (an adapter's turn) goes on;
// the part after it is delivered.
func TestR118bridgeDeliveryEmitFaults(t *testing.T) {
	for _, f := range r118Faults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			var reports []string
			var mu sync.Mutex
			ch := NewChannel(ChannelOptions{Connect: newConnector().connect, Decode: decodeFake, OnBridgeError: func(p *harness.ErrorPart) {
				mu.Lock()
				reports = append(reports, fmt.Sprint(p.Error))
				mu.Unlock()
			}})
			calls := 0
			emit := func(harness.StreamPart) {
				calls++
				if calls == 1 {
					f.do()
				}
			}
			d := NewDelivery(ch)
			d.Part(emit, &harness.TextDeltaPart{})
			d.Part(emit, &harness.TextDeltaPart{})
			d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
			mu.Lock()
			n := len(reports)
			mu.Unlock()
			if n != 1 || calls != 2 {
				t.Fatalf("reports = %d (want 1), emit calls = %d (want 2): %v", n, calls, reports)
			}
			ch.Close()
			snap.Settled(t)
		})
	}
}
