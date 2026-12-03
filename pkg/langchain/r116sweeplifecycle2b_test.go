package langchain

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Round 116, slice sweep-lifecycle2b: the adapter runs the caller's
// StreamCallbacks on its own goroutine. Every func field (found by reflection)
// panics in a child process: the process must survive, the output and error
// channels must close, and the panic must come out as the stream's error.

func TestR116Sweep2bLangchainCallbackPanicChild(t *testing.T) {
	field := os.Getenv("R116_LC_FIELD")
	if field == "" {
		t.Skip("child of TestR116Sweep2bLangchainCallbackPanic")
	}
	cb := &StreamCallbacks{}
	f := reflect.ValueOf(cb).Elem().FieldByName(field)
	f.Set(reflect.MakeFunc(f.Type(), func([]reflect.Value) []reflect.Value { panic("r116 callback panic: " + field) }))
	events := make(chan StreamEvent, 4)
	events <- StreamEvent{Mode: "messages", Data: []interface{}{map[string]interface{}{"type": "AIMessageChunk", "content": "hi", "id": "m1"}, map[string]interface{}{}}}
	events <- StreamEvent{Mode: "values", Data: map[string]interface{}{"x": 1}}
	if field == "OnError" || field == "OnAbort" {
		events <- StreamEvent{Err: fmt.Errorf("upstream failed")}
	}
	close(events)
	ctx := context.Background()
	if field == "OnAbort" {
		c, cancel := context.WithCancel(ctx)
		defer cancel()
		cancel()
		ctx = c
	}
	out, errs := ToUIMessageStreamWithCallbacks(ctx, events, cb)
	done := make(chan error, 1)
	go func() {
		for range out {
		}
		done <- <-errs
	}()
	select {
	case err := <-done:
		if err == nil {
			fmt.Println("R116-NOERR the panic was swallowed without an error")
			os.Exit(4)
		}
		fmt.Println("R116-OK", err)
	case <-time.After(10 * time.Second):
		fmt.Println("R116-HANG")
		os.Exit(3)
	}
}

func TestR116Sweep2bLangchainCallbackPanic(t *testing.T) {
	if testing.Short() {
		t.Skip("child processes")
	}
	ct := reflect.TypeOf(StreamCallbacks{})
	n := 0
	for i := 0; i < ct.NumField(); i++ {
		f := ct.Field(i)
		if f.Type.Kind() != reflect.Func {
			continue
		}
		n++
		name := f.Name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116Sweep2bLangchainCallbackPanicChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_LC_FIELD="+name)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R116-OK") {
				tail := string(out)
				if len(tail) > 1500 {
					tail = tail[:1500]
				}
				t.Fatalf("child failed (%v):\n%s", err, tail)
			}
		})
	}
	if n == 0 {
		t.Fatal("no func fields found")
	}
}

// The raw / any converters start a helper goroutine that reads the caller's
// channel: when the ctx ends and the producer never sends or closes, it must
// not stay blocked on that channel.
func TestR116Sweep2bLangchainHelperGoroutineEndsWithCtx(t *testing.T) {
	for _, name := range []string{"raw", "any"} {
		t.Run(name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			for i := 0; i < 20; i++ {
				ctx, cancel := context.WithCancel(context.Background())
				var o <-chan ai.UIMessageChunk
				var errs <-chan error
				if name == "raw" {
					o, errs = ToUIMessageStreamFromRaw(ctx, make(chan []interface{})) // never sent to, never closed
				} else {
					o, errs = ToUIMessageStreamFromAny(ctx, make(chan interface{}))
				}
				cancel()
				for range o {
				}
				<-errs
			}
			deadline := time.Now().Add(3 * time.Second)
			for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if n := runtime.NumGoroutine(); n > before+2 {
				t.Errorf("goroutines %d -> %d: helper goroutines stay blocked on a channel nobody feeds", before, n)
			}
		})
	}
}
