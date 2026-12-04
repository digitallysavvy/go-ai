package ai

// Round 118 core: the speech cancel watcher runs fail() on its own goroutine,
// and fail() calls the CALLER's TextStream.Cancel while no model stream owns
// the text stream. Each fault kind of that Cancel, with the ctx cancelled while
// DoStreamSpeech is pending, in a child process (an unrecovered panic on the
// watcher goroutine ends the process). Oracle: the process survives, the
// result's accessor fails with the cancellation, no goroutine is left.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r118swText struct{ kind string }

func (r118swText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	return nil, io.EOF
}
func (s r118swText) Cancel(reason error) {
	switch s.kind {
	case "panic-string":
		panic("text cancel panic")
	case "panic-nil":
		panic(nil)
	case "goexit":
		runtime.Goexit()
	}
}

func TestR118coreSpeechWatcherChild(t *testing.T) {
	kind := os.Getenv("R118_SW_CASE")
	if kind == "" {
		t.Skip("child")
	}
	snap := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &mockStreamingSpeechModel{doStream: func(ctx context.Context, o *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	res, err := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: m, TextStream: r118swText{kind}})
	if err != nil {
		fmt.Println("R118-RESULT start-error", err)
		return
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { _, e := res.Usage(); done <- e }()
	select {
	case e := <-done:
		left := snap.Wait(5 * time.Second)
		fmt.Printf("R118-RESULT err=%v left=%d\n", e != nil, len(left))
	case <-time.After(10 * time.Second):
		fmt.Println("R118-RESULT hang")
	}
}

func TestR118coreSpeechWatcherTextCancelFaults(t *testing.T) {
	if os.Getenv("R118_SW_CASE") != "" {
		t.Skip("child")
	}
	for _, kind := range []string{"none", "panic-string", "panic-nil", "goexit"} {
		kind := kind
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestR118coreSpeechWatcherChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R118_SW_CASE="+kind)
			outb, err := cmd.CombinedOutput()
			out := string(outb)
			i := strings.Index(out, "R118-RESULT ")
			if err != nil || i < 0 {
				if len(out) > 1000 {
					out = out[:1000]
				}
				t.Fatalf("the process ended (%v):\n%s", err, out)
			}
			if line := strings.SplitN(out[i:], "\n", 2)[0]; line != "R118-RESULT err=true left=0" {
				t.Fatalf("%s", line)
			}
		})
	}
}

// The model ignores the ctx (DoStreamSpeech stays pending), so only the
// watcher can settle the result: a panic or Goexit in the caller's
// TextStream.Cancel must not stop it from doing so.
func TestR118coreSpeechWatcherSettlesWhenTextCancelFailsAndModelIgnoresCtx(t *testing.T) {
	for _, kind := range []string{"none", "panic-string", "panic-nil", "goexit"} {
		kind := kind
		t.Run(kind, func(t *testing.T) {
			snap := gosnap.Take()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			release := make(chan struct{})
			m := &mockStreamingSpeechModel{doStream: func(ctx context.Context, o *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				<-release
				return nil, io.EOF
			}}
			errs := make(chan error, 4)
			res, err := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: m, TextStream: r118swText{kind}, OnError: func(e error) { errs <- e }})
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			done := make(chan error, 1)
			go func() { _, e := res.Usage(); done <- e }()
			select {
			case e := <-done:
				if e == nil {
					t.Error("the result did not fail")
				}
			case <-time.After(10 * time.Second):
				t.Error("hang: the watcher did not settle the result")
			}
			close(release)
			snap.Settled(t)
		})
	}
}
