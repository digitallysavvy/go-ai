package ai

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r113sleepsWaitBlocked returns once at least n goroutines are parked in a
// sync.Cond wait whose stack contains frag. It replaces a sleep that was meant
// to let a reader block before the test wakes it: the scheduler state is
// observed, not guessed. The 30 s limit is a hang net.
func r113sleepsWaitBlocked(t *testing.T, frag string, n int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		count := 0
		for _, g := range strings.Split(string(buf), "\n\n") {
			if strings.Contains(g, frag) && strings.Contains(g, "sync.runtime_notifyListWait") {
				count++
			}
		}
		if count >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutine(s) never blocked in a cond wait at %q", n, frag)
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond) // poll interval of a condition wait
	}
}

// TS to-ui-message-chunk.ts 'abort': a plain streamText run that is aborted
// ends its UI stream with the `abort` part; only a WorkflowAgent run (TS
// closeOutput) ends with `finish`. The plain StreamText path is unchanged.
func TestR113sleepsPlainStreamTextUIAbortEndsWithAbort(t *testing.T) {
	for _, form := range []string{"standalone", "method"} {
		for _, workflow := range []bool{false, true} {
			block := make(chan struct{})
			reading := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			internal := &InternalOptions{}
			if workflow {
				aibridge.SetWorkflowStreamHooks(internal, func(aibridge.StreamDoneInfo) {})
			}
			r, err := StreamText(ctx, StreamTextOptions{Prompt: "p", Internal: internal,
				Model: &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return &r82streamStalledStream{block: block, reading: reading}, nil
				}}})
			if err != nil {
				t.Fatal(err)
			}
			var ch <-chan UIMessageChunk
			var errc <-chan error
			if form == "method" {
				ch, errc = r.ToUIMessageStream(context.Background()) //nolint:staticcheck // the deprecated form must agree
			} else {
				ch, errc = ToUIMessageStream(context.Background(), r.Stream())
			}
			select {
			case <-reading:
			case <-time.After(30 * time.Second): // hang net
				t.Fatal("the provider read never started")
			}
			cancel()
			var types []string
			for c := range ch {
				types = append(types, fmt.Sprint(c["type"]))
			}
			<-errc
			close(block)
			want := "abort"
			if workflow {
				want = "finish"
			}
			if got := types[len(types)-1]; got != want {
				t.Fatalf("workflow=%v: UI stream ends with %q, want %q (%v)", workflow, got, want, types)
			}
			if err := r.Err(); err == nil {
				t.Fatalf("workflow=%v: Err() = nil after the abort", workflow)
			}
		}
	}
}
