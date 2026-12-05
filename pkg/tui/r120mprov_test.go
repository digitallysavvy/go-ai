package tui

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r120faultStream struct {
	next   func() (*provider.StreamChunk, error)
	closed atomic.Int32
	closeF func()
}

func (s *r120faultStream) Next() (*provider.StreamChunk, error) { return s.next() }
func (s *r120faultStream) Err() error                           { return nil }
func (s *r120faultStream) Close() error {
	s.closed.Add(1)
	if s.closeF != nil {
		s.closeF()
	}
	return nil
}

// Round 120: the pump goroutine of a StreamRenderSource runs the caller's
// stream under guard.Go. A panic or a runtime.Goexit in Next is the error the
// reader gets (a panic ended the process before), the stream is closed once,
// and Close of the source returns.
func TestR120mprovPumpFaultsAreTheReadersError(t *testing.T) {
	for name, tc := range map[string]struct {
		next func() (*provider.StreamChunk, error)
		want string
	}{
		"panic":  {func() (*provider.StreamChunk, error) { panic("boom") }, "stream pump panicked: boom"},
		"goexit": {func() (*provider.StreamChunk, error) { runtime.Goexit(); return nil, nil }, "stream pump ended its goroutine (runtime.Goexit) without returning"},
	} {
		for i := 0; i < 30; i++ {
			st := &r120faultStream{next: tc.next}
			src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
			_, err := src.Next(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s #%d: Next = %v, want %q", name, i, err, tc.want)
			}
			if err := src.Close(); err != nil {
				t.Fatalf("%s: Close = %v", name, err)
			}
			if n := st.closed.Load(); n != 1 {
				t.Fatalf("%s: stream closed %d times", name, n)
			}
			// after the fault the pump is over: the source reads as ended
			if _, err := src.Next(context.Background()); err == nil {
				t.Fatalf("%s: a Next after the fault returned no error", name)
			}
		}
	}
}

// A fault of the stream's own Close (the pump closes it on its way out) never
// keeps the source's Close from returning, and the channels close after it.
func TestR120mprovPumpCloseFaultsDoNotHoldTheSource(t *testing.T) {
	for name, closeF := range map[string]func(){
		"panic":  func() { panic("close boom") },
		"goexit": func() { runtime.Goexit() },
	} {
		st := &r120faultStream{next: func() (*provider.StreamChunk, error) { return nil, context.Canceled }, closeF: closeF}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		if _, err := src.Next(context.Background()); err == nil {
			t.Fatalf("%s: no error", name)
		}
		if err := src.Close(); err != nil {
			t.Fatalf("%s: Close = %v", name, err)
		}
	}
}

// formatValue shows a value whose MarshalJSON panics like an unencodable one.
type r120badValue struct{}

func (r120badValue) MarshalJSON() ([]byte, error) { panic("marshal boom") }

func TestR120mprovFormatValueSurvivesAFaultingMarshaler(t *testing.T) {
	if got := formatValue(r120badValue{}); got == "" {
		t.Fatal("formatValue returned nothing")
	}
}
