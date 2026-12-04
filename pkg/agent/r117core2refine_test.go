package agent

// Round 117 core2: the agent loop's ExperimentalRefineToolInput refiner ends
// with each kind of failure, blocks until the caller's cancel, or re-enters
// the SDK, through Generate and Stream, in a child process. Oracle: the
// process survives and the call ends.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR117core2AgentRefineChild(t *testing.T) {
	c := os.Getenv("R117C2_AREFINE")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	entry, kind := p[0], p[1]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if kind == "block" {
		go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	}
	refine := func(ctx context.Context, o ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
		switch kind {
		case "return-error":
			return nil, errors.New("refiner failed")
		case "block":
			<-ctx.Done()
			return nil, ctx.Err()
		case "reenter":
			m := &r117c2sdModel{script: []string{"text"}}
			_, _ = NewToolLoopAgent(AgentConfig{Model: m}).Generate(context.Background(), AgentGenerateOptions{Prompt: "nested"})
			return o.ToolCall.Arguments, nil
		case "panic-error":
			panic(errors.New("refiner panic"))
		case "panic-string":
			panic("refiner panic")
		case "panic-nil":
			panic(nil)
		case "goexit":
			runtime.Goexit()
		}
		return o.ToolCall.Arguments, nil
	}
	a := NewToolLoopAgent(AgentConfig{Model: &r117c2sdModel{script: []string{"call", "text"}}, Tools: r117c2sdTools(),
		ExperimentalRefineToolInput: map[string]ai.ToolInputRefiner{"t": refine}, StopWhen: []ai.StopCondition{ai.IsStepCount(4)}})
	done := make(chan struct{})
	outcome := "exited"
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				outcome = "recovered"
			}
		}()
		var err error
		switch entry {
		case "Generate":
			_, err = a.Generate(ctx, AgentGenerateOptions{Prompt: "p"})
		case "Stream":
			var res *ai.StreamTextResult
			res, err = a.Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "p"}})
			if err == nil {
				_, err = res.ReadAll()
			}
		}
		outcome = fmt.Sprintf("err=%v", err != nil)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		outcome = "hang"
	}
	fmt.Printf("R117-RESULT %s\n", outcome)
}

func TestR117core2AgentRefineFaults(t *testing.T) {
	if os.Getenv("R117C2_AREFINE") != "" {
		t.Skip("child")
	}
	_ = types.Tool{}
	for _, entry := range []string{"Generate", "Stream"} {
		for _, kind := range []string{"none", "return-error", "panic-error", "panic-string", "panic-nil", "goexit", "block", "reenter"} {
			entry, kind := entry, kind
			t.Run(entry+"/"+kind, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(os.Args[0], "-test.run=^TestR117core2AgentRefineChild$", "-test.v")
				cmd.Env = append(os.Environ(), "R117C2_AREFINE="+entry+"|"+kind)
				outb, err := cmd.CombinedOutput()
				out := string(outb)
				i := strings.Index(out, "R117-RESULT ")
				if err != nil || i < 0 {
					if len(out) > 1200 {
						out = out[:1200]
					}
					t.Fatalf("the process ended (%v):\n%s", err, out)
				}
				line := strings.TrimSpace(strings.SplitN(out[i+len("R117-RESULT "):], "\n", 2)[0])
				if line == "hang" {
					t.Fatalf("a refiner that ends with %s hangs the call", kind)
				}
				if strings.HasPrefix(kind, "panic") && line != "recovered" && line != "err=true" {
					t.Fatalf("%s: panic gives %q, want recovered or an error", entry, line)
				}
			})
		}
	}
}
