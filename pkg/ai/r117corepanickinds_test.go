package ai

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

type r117corePanicValue struct{ a, b int }

// r117c2CallCtx is the context of the call under test (set by r116pRunEntry).
var r117c2CallCtx atomic.Pointer[context.Context]

// r117c2Reenter runs a complete nested call (generate and stream) from inside
// a callback of the outer call.
func r117c2Reenter() {
	ctx := context.Background()
	m := &r117c2Model{point: "none", ctx: ctx}
	_, _ = GenerateText(ctx, GenerateTextOptions{Model: m, Prompt: "nested"})
	if r, err := StreamText(ctx, StreamTextOptions{Model: m, Prompt: "nested"}); err == nil {
		_, _ = r.ReadAll()
	}
}

// r117coreRaise is what every installed callback of the r116 callback-panic
// matrix does: it ends the callback with the kind of panic the child process
// was started with (R117_PANIC_KIND; default a string).
func r117coreRaise() {
	switch os.Getenv("R117_PANIC_KIND") {
	case "error":
		panic(errors.New("caller callback error panic"))
	case "nil":
		panic(nil)
	case "custom":
		panic(r117corePanicValue{1, 2})
	case "goexit":
		runtime.Goexit()
	case "block":
		// returns once the call's context is cancelled (r116pRunEntry does it
		// after a delay), as a callback waiting on the caller's own signal
		if p := r117c2CallCtx.Load(); p != nil {
			<-(*p).Done()
		}
		return
	case "reenter":
		// a callback that calls back into the SDK from inside the call
		r117c2Reenter()
		return
	}
	panic("caller callback panic")
}

// Contract: whatever a caller callback panics with (error, nil, a struct) or
// however it ends (runtime.Goexit), the process survives and the call ends
// (never hangs); a callback whose result decides the run fails the call.
func TestR117coreCallbackPanicKinds(t *testing.T) {
	if os.Getenv("R116_PANIC_CASE") != "" {
		t.Skip("child")
	}
	for _, kind := range []string{"error", "nil", "custom", "goexit"} {
		for _, entry := range r116pEntries() {
			leaves := r116pLeaves(entry)
			sort.Slice(leaves, func(i, j int) bool { return leaves[i].path < leaves[j].path })
			for _, l := range leaves {
				l := l
				kind := kind
				entry := entry
				t.Run(kind+"/"+entry+"/"+strings.TrimPrefix(l.path, entry+"Options."), func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR116SweepLifecycle2aPanicChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R116_PANIC_CASE="+entry+"|"+l.path, "R117_PANIC_KIND="+kind)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					i := strings.Index(out, "R116-RESULT ")
					if err != nil || i < 0 {
						tail := out
						if len(tail) > 1200 {
							tail = tail[:1200]
						}
						t.Fatalf("the process ended (%v):\n%s", err, tail)
					}
					line := strings.SplitN(out[i:], "\n", 2)[0]
					name := l.path[strings.LastIndex(l.path, ".")+1:]
					key := entry + "/" + strings.TrimPrefix(l.path, entry+"Options.")
					if _, listed := r116pNotReached[key]; listed || strings.Contains(line, "not-reached") {
						t.Skip("not reached")
					}
					switch {
					case strings.Contains(line, "outcome=hang"):
						t.Fatalf("%s in the callback hangs the call: %s", kind, line)
					case kind == "goexit" && strings.Contains(line, "outcome=exited"):
						// the caller's own goroutine was ended: the caller asked for it
					case r116pMustError[name] && entry != "CreateUIMessageStreamWithOptions" && !strings.Contains(line, "outcome=error") && !strings.Contains(line, "outcome=recovered"):
						t.Fatalf("%s in this callback must fail the call with an error: %s", kind, line)
					}
					t.Log(line)
				})
			}
		}
	}
}
