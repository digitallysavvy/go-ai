package ai

// Round 117 core2: the tool input refiners (ExperimentalRefineToolInput,
// ParseToolCallOptions.RefineToolInput: a map of func values the field walker
// of the r116 matrix does not see). Each refiner ends with each kind of
// failure, blocks until the caller's cancel, or re-enters the SDK, through
// GenerateText, StreamText and ParseToolCall, in a child process. Oracle: the
// process survives and the call ends (never a hang); a panic reaches the
// caller's goroutine at a synchronous entry or fails the call with an error
// at the streaming one, and is never taken for a refiner that returned.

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

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r117c2Refiner(kind string, cancel context.CancelFunc) ToolInputRefiner {
	return func(ctx context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
		switch kind {
		case "return-error":
			return nil, errors.New("refiner failed")
		case "block":
			<-ctx.Done()
			return nil, ctx.Err()
		case "reenter":
			r117c2Reenter()
			return o.ToolCall.Arguments, nil
		case "none":
			return o.ToolCall.Arguments, nil
		case "goexit":
			runtime.Goexit()
		default:
			_ = r117c2Raise(kind)
		}
		return nil, nil
	}
}

func TestR117core2RefineChild(t *testing.T) {
	c := os.Getenv("R117C2_REFINE")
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
	refiners := map[string]ToolInputRefiner{"t": r117c2Refiner(kind, cancel)}
	var outcome string
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				outcome = "recovered"
			}
		}()
		completed := false
		defer func() {
			if !completed && outcome == "" {
				outcome = "exited"
			}
		}()
		var err error
		steps := 0
		switch entry {
		case "GenerateText":
			m := &r117sdModel{script: []r117sdStep{{"call"}, {"text"}}}
			var res *GenerateTextResult
			res, err = GenerateText(ctx, GenerateTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{r116pTool()}, ExperimentalRefineToolInput: refiners, StopWhen: []StopCondition{StepCountIs(4)}})
			if res != nil {
				steps = len(res.Steps)
			}
		case "StreamText":
			m := &r117sdModel{script: []r117sdStep{{"call"}, {"text"}}}
			var res *StreamTextResult
			res, err = StreamText(ctx, StreamTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{r116pTool()}, ExperimentalRefineToolInput: refiners, StopWhen: []StopCondition{StepCountIs(4)}})
			if err == nil {
				_, err = res.ReadAll()
				if err == nil {
					err = res.Err()
				}
				steps = len(res.Steps())
			}
		case "ParseToolCall":
			tool := r116pTool()
			_, err = ParseToolCall(ctx, ParseToolCallOptions{ToolCall: *r117sdCall("call", 1), Tools: []types.Tool{tool}, RefineToolInput: refiners})
		}
		completed = true
		outcome = fmt.Sprintf("err=%v steps=%d", err != nil, steps)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		outcome = "hang"
	}
	fmt.Printf("R117-RESULT %s\n", outcome)
}

func TestR117core2RefineFaults(t *testing.T) {
	if os.Getenv("R117C2_REFINE") != "" {
		t.Skip("child")
	}
	results := map[string]string{}
	var mu = make(chan struct{}, 1)
	run := func(t *testing.T, entry, kind string) string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR117core2RefineChild$", "-test.v")
		cmd.Env = append(os.Environ(), "R117C2_REFINE="+entry+"|"+kind)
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
		mu <- struct{}{}
		results[entry+"|"+kind] = line
		<-mu
		return line
	}
	kinds := []string{"none", "return-error", "panic-error", "panic-string", "panic-nil", "panic-struct", "panic-int", "goexit", "block", "reenter"}
	for _, entry := range []string{"GenerateText", "StreamText", "ParseToolCall"} {
		for _, kind := range kinds {
			entry, kind := entry, kind
			t.Run(entry+"/"+kind, func(t *testing.T) {
				t.Parallel()
				if line := run(t, entry, kind); line == "hang" {
					t.Fatalf("%s: a refiner that ends with %s hangs the call", entry, kind)
				}
			})
		}
	}
	t.Cleanup(func() {
		for _, entry := range []string{"GenerateText", "StreamText", "ParseToolCall"} {
			want := results[entry+"|return-error"]
			for _, k := range []string{"panic-error", "panic-string", "panic-nil", "panic-struct", "panic-int"} {
				got := results[entry+"|"+k]
				// a synchronous entry lets the panic reach the caller's own goroutine
				// (recovered); the streaming entry fails the call with an error; a panic
				// is never swallowed as a refiner that returned the input
				if got != "recovered" && !strings.HasPrefix(got, "err=true") {
					t.Errorf("%s: %s gives %q (return-error gives %q): want recovered or an error", entry, k, got, want)
				}
			}
		}
	})
}
