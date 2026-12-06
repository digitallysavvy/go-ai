package harness

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 118 harness: a caller-implemented PromptControl whose Done / Err fault,
// and a sandbox setup that faults. Fault kind x entry point; the first runs in
// a child process (a panic used to end the process).

type r118faultControl struct {
	PromptControl
	target string
	do     func()
}

func (c r118faultControl) Done() <-chan struct{} {
	if c.target == "Done" {
		c.do()
	}
	return c.PromptControl.Done()
}

func (c r118faultControl) Err() error {
	if c.target == "Err" {
		c.do()
	}
	return c.PromptControl.Err()
}

func TestR118harnessControlFaultsChild(t *testing.T) {
	if os.Getenv("R118_CHILD") == "" {
		t.Skip("child of TestR118harnessControlFaults")
	}
	for _, target := range []string{"Done", "Err"} {
		for _, f := range r118dFaults {
			snap := gosnap.Take()
			mock := newScriptedHarness(
				func(emit func(StreamPart)) {
					emit(&StreamStartPart{})
					emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
					emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
				}, nil)
			ms := mock.session.(*mockSession)
			inner := ms.doPromptTurn
			tgt, do := target, f.do
			ms.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				c, err := inner(ctx, o)
				if err != nil {
					return nil, err
				}
				return r118faultControl{PromptControl: c, target: tgt, do: do}, nil
			}
			out := runPrompt(context.Background(), runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
			fin := make(chan struct{})
			go func() {
				stream := out.Result.Stream()
				for {
					if _, err := stream.Next(); err != nil {
						break
					}
				}
				testwait.Recv(t, out.Done)
				close(fin)
			}()
			select {
			case <-fin:
			case <-time.After(30 * time.Second):
				t.Fatalf("%s/%s: HANG", target, f.name)
			}
			snap.Settled(t)
		}
	}
}

func TestR118harnessControlFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("child process")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestR118harnessControlFaultsChild$", "-test.v")
	cmd.Env = append(os.Environ(), "R118_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 3000 {
			tail = tail[len(tail)-3000:]
		}
		t.Fatalf("the child process did not survive / a cell failed (%v):\n%s", err, tail)
	}
}

// A sandbox setup that panics or ends its goroutine is the operation's error
// and the next operation retries it.
func TestR118harnessSandboxSetupFaults(t *testing.T) {
	for _, f := range r118dFaults {
		t.Run(f.name, func(t *testing.T) {
			snap := gosnap.Take()
			calls := 0
			g := &sandboxSetupGate{setup: func(context.Context) error {
				calls++
				if calls == 1 {
					f.do()
				}
				return nil
			}}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := g.ensure(ctx)
			if err == nil || ctx.Err() != nil {
				t.Fatalf("first ensure = %v (ctx %v), want the fault as an error before the net", err, ctx.Err())
			}
			if !strings.Contains(err.Error(), "sandbox setup") {
				t.Fatalf("error = %v", err)
			}
			if err := g.ensure(ctx); err != nil {
				t.Fatalf("the retry failed: %v", err)
			}
			snap.Settled(t)
		})
	}
}
