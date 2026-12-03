package llamaindex

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Round 116, slice sweep-lifecycle2b: every StreamCallbacks func field (found
// by reflection) panics in a child process; the process survives, both
// channels close and the panic is the stream's error.

func TestR116Sweep2bLlamaindexCallbackPanicChild(t *testing.T) {
	field := os.Getenv("R116_LI_FIELD")
	if field == "" {
		t.Skip("child of TestR116Sweep2bLlamaindexCallbackPanic")
	}
	cb := &StreamCallbacks{}
	f := reflect.ValueOf(cb).Elem().FieldByName(field)
	f.Set(reflect.MakeFunc(f.Type(), func([]reflect.Value) []reflect.Value { panic("r116 callback panic: " + field) }))
	stream := make(chan EngineResponse, 3)
	stream <- EngineResponse{Delta: "  hi"}
	stream <- EngineResponse{Delta: " there"}
	close(stream)
	out, errs := ToUIMessageStream(context.Background(), stream, cb)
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

func TestR116Sweep2bLlamaindexCallbackPanic(t *testing.T) {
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
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116Sweep2bLlamaindexCallbackPanicChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_LI_FIELD="+name)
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
