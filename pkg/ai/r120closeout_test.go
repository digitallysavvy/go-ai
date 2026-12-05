package ai

// Round 120 closeout: the hand-written recovers of ui_message_stream.go moved
// onto guard.Call / guard.CallIsolated and rebuild the stream error from
// guard.Fault.Value. Cells: site x fault kind x consumer (waiting, late). The
// stream's error is the panic value itself when it is an error (identity, no
// method of it called), the documented text for any other value, and some
// error for a Goexit; no hang; the channels close.

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r120coErr struct{ s string }

func (e *r120coErr) Error() string { return e.s }

// r120coFault is one kind of fault of a callback.
type r120coFault struct {
	name string
	v    any  // the panic value (when !exit)
	exit bool // runtime.Goexit instead of a panic
	nilv bool // panic(nil)
}

func (f r120coFault) fire() {
	switch {
	case f.exit:
		runtime.Goexit()
	case f.nilv:
		panic(nil) //nolint:govet
	default:
		panic(f.v)
	}
}

func r120coFaults() []r120coFault {
	out := []r120coFault{
		{name: "panic-error", v: &r120coErr{"boom error"}},
		{name: "panic-string", v: "boom string"},
		{name: "panic-nil", nilv: true},
		{name: "goexit", exit: true},
	}
	for _, pv := range panicvals.All() {
		if strings.HasPrefix(pv.Name, "error-") || pv.Name == "stringer-goexit" {
			out = append(out, r120coFault{name: pv.Name, v: pv.V})
		}
	}
	return out
}

// check asserts err is what the fault must become. It never calls a method of
// err when the panic value is an error.
func (f r120coFault) check(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: the stream ended cleanly", f.name)
	}
	if f.exit || f.nilv {
		return
	}
	if _, isErr := f.v.(error); isErr {
		if any(err) != f.v {
			t.Fatalf("%s: the stream error is not the panic value itself (identity lost)", f.name)
		}
		return
	}
	if _, isStr := f.v.(string); isStr && !strings.Contains(err.Error(), "boom string") {
		t.Fatalf("%s: stream error %q does not carry the panic text", f.name, err.Error())
	}
}

// r120coDrain reads the stream to its end and returns the first error.
func r120coDrain(t *testing.T, out <-chan UIMessageChunk, errCh <-chan error, gate <-chan struct{}) error {
	t.Helper()
	_, err := r120coDrainChunks(t, out, errCh, gate)
	return err
}

func r120coDrainChunks(t *testing.T, out <-chan UIMessageChunk, errCh <-chan error, gate <-chan struct{}) ([]UIMessageChunk, error) {
	t.Helper()
	var chunks []UIMessageChunk
	if gate != nil {
		select {
		case <-gate:
		case <-time.After(60 * time.Second):
			t.Fatal("the faulting callback never ran")
		}
	}
	end := time.After(60 * time.Second) // failure net only
	for out != nil {
		select {
		case c, ok := <-out:
			if !ok {
				out = nil
			} else {
				chunks = append(chunks, c)
			}
		case <-end:
			t.Fatal("HANG: the output channel never closed")
		}
	}
	var first error
	for errCh != nil {
		select {
		case e, ok := <-errCh:
			if !ok {
				errCh = nil
			} else if first == nil {
				first = e
			}
		case <-end:
			t.Fatal("HANG: the error channel never closed")
		}
	}
	return chunks, first
}

func r120coStepChunks(w UIMessageStreamWriter) {
	w.Write(UIMessageChunk{"type": "start"})
	w.Write(UIMessageChunk{"type": "start-step"})
	w.Write(UIMessageChunk{"type": "finish-step"})
	w.Write(UIMessageChunk{"type": "finish"})
}

func TestR120closeoutCreateUIStreamFaultCells(t *testing.T) {
	sites := []struct {
		name string
		late bool // the consumer starts reading only after the callback faulted
		mk   func(f r120coFault, gate chan struct{}) UIMessageStreamOptions
	}{
		{"generate-id", true, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{
				GenerateMessageID: func() string { close(gate); f.fire(); return "" },
				Execute:           func(UIMessageStreamWriter) {},
			}
		}},
		{"execute-error-chunk", true, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{Execute: func(UIMessageStreamWriter) { close(gate); f.fire() }}
		}},
		{"on-end", true, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) {},
				OnEnd:   func(map[string]interface{}) { close(gate); f.fire() },
			}
		}},
		{"on-error-after-execute-error", true, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) { panic(errors.New("execute failed")) },
				OnError: func(error) string { close(gate); f.fire(); return "" },
			}
		}},
		{"on-error-for-error-chunk", false, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{
				Execute: func(w UIMessageStreamWriter) { w.Write(UIMessageChunk{"type": "error", "errorText": "x"}) },
				OnEnd:   func(map[string]interface{}) {},
				OnError: func(error) string { f.fire(); return "" },
			}
		}},
		{"on-error-after-step-end-panic", false, func(f r120coFault, gate chan struct{}) UIMessageStreamOptions {
			return UIMessageStreamOptions{
				Execute:   r120coStepChunks,
				OnStepEnd: func(map[string]interface{}) { panic(errors.New("step end failed")) },
				OnError:   func(error) string { f.fire(); return "" },
			}
		}},
	}
	for _, site := range sites {
		for _, f := range r120coFaults() {
			for _, late := range []bool{false, true} {
				if late && !site.late {
					continue
				}
				name := site.name + "/" + f.name
				if late {
					name += "/late"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					gate := make(chan struct{})
					out, errCh := CreateUIMessageStreamWithOptions(context.Background(), site.mk(f, gate))
					var g chan struct{}
					if late {
						g = gate
					}
					if site.name == "execute-error-chunk" {
						// A fault of Execute is written as an error chunk
						// (TS handleError), not a stream error.
						chunks, err := r120coDrainChunks(t, out, errCh, g)
						if err != nil {
							t.Fatalf("a fault of Execute failed the stream: %v", err)
						}
						if len(chunks) == 0 || chunks[len(chunks)-1]["type"] != "error" {
							t.Fatalf("no error chunk for the fault of Execute: %v", chunks)
						}
						return
					}
					f.check(t, r120coDrain(t, out, errCh, g))
				})
			}
		}
	}
}

// A Goexit in OnStepEnd (or its onError) ends the consumer goroutine: the
// stream fails and the writers do not block. A panic in OnStepEnd with a
// well-behaved onError is reported through onError and the stream goes on.
func TestR120closeoutCreateUIStreamStepEnd(t *testing.T) {
	for _, f := range r120coFaults() {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			out, errCh := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
				Execute:   r120coStepChunks,
				OnStepEnd: func(map[string]interface{}) { f.fire() },
			})
			err := r120coDrain(t, out, errCh, nil)
			if f.exit {
				f.check(t, err)
			} else if err != nil {
				t.Fatalf("a panicking onStepEnd with a normal onError failed the stream: %v", err)
			}
		})
	}
}

func r120coTextSource(chunks ...provider.StreamChunk) provider.TextStream {
	return testutil.NewMockTextStream(chunks)
}

func TestR120closeoutToUIMessageStreamFaultCells(t *testing.T) {
	finish := provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: "stop"}
	sites := []struct {
		name string
		src  func() provider.TextStream
		mk   func(f r120coFault) UIMessageStreamResultOptions
	}{
		{"generate-id", func() provider.TextStream { return r120coTextSource(finish) }, func(f r120coFault) UIMessageStreamResultOptions {
			return UIMessageStreamResultOptions{GenerateMessageID: func() string { f.fire(); return "" }}
		}},
		{"on-end", func() provider.TextStream { return r120coTextSource(finish) }, func(f r120coFault) UIMessageStreamResultOptions {
			return UIMessageStreamResultOptions{OnEnd: func(map[string]interface{}) { f.fire() }}
		}},
		{"on-error", func() provider.TextStream {
			return r120coTextSource(provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("generation failed"), Text: "generation failed"})
		}, func(f r120coFault) UIMessageStreamResultOptions {
			return UIMessageStreamResultOptions{OnError: func(error) string { f.fire(); return "" }}
		}},
		{"message-metadata", func() provider.TextStream { return r120coTextSource(finish) }, func(f r120coFault) UIMessageStreamResultOptions {
			return UIMessageStreamResultOptions{MessageMetadata: func(map[string]interface{}) map[string]interface{} { f.fire(); return nil }}
		}},
		{"on-error-after-step-end-panic", func() provider.TextStream {
			return r120coTextSource(provider.StreamChunk{Type: provider.ChunkTypeStart}, provider.StreamChunk{Type: provider.ChunkTypeStartStep}, provider.StreamChunk{Type: provider.ChunkTypeFinishStep}, finish)
		}, func(f r120coFault) UIMessageStreamResultOptions {
			return UIMessageStreamResultOptions{
				OnStepEnd: func(map[string]interface{}) { panic(errors.New("step end failed")) },
				OnError:   func(error) string { f.fire(); return "" },
			}
		}},
	}
	for _, site := range sites {
		for _, f := range r120coFaults() {
			t.Run(site.name+"/"+f.name, func(t *testing.T) {
				t.Parallel()
				out, errCh := ToUIMessageStream(context.Background(), site.src(), site.mk(f))
				f.check(t, r120coDrain(t, out, errCh, nil))
			})
		}
	}
}
