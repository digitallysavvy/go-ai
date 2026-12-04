package jsonstr

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r118csGoexit struct{}

func (r118csGoexit) MarshalJSON() ([]byte, error) { runtime.Goexit(); return nil, nil }

type r118csGoexitText struct{}

func (r118csGoexitText) MarshalText() ([]byte, error) { runtime.Goexit(); return nil, nil }

// A marshaler that ends its goroutine (runtime.Goexit) is the encode's error
// (and the caller's goroutine goes on), as a panic is.
func TestR118callersweepStdMarshalRecoveringGoexit(t *testing.T) {
	values := map[string]interface{}{
		"marshaljson": r118csGoexit{},
		"marshaltext": r118csGoexitText{},
		"nested":      map[string]interface{}{"a": []interface{}{r118csGoexit{}}},
		"mapkey":      map[r118csGoexitText]int{{}: 1},
	}
	for name, v := range values {
		for fn, f := range map[string]func(interface{}) ([]byte, error){"StdMarshalRecovering": StdMarshalRecovering, "Marshal": Marshal} {
			done := make(chan error, 1)
			reached := false
			go func() {
				defer func() { done <- nil }()
				_, err := f(v)
				reached = true
				if err == nil || !errors.Is(err, cycleguard.ErrMarshalPanic) || !strings.Contains(err.Error(), "Goexit") {
					t.Errorf("%s/%s: error = %v", fn, name, err)
				}
			}()
			<-done
			if !reached {
				t.Errorf("%s/%s: a Goexit in the marshaler ended the caller's goroutine", fn, name)
			}
		}
	}
}

func BenchmarkR118callersweepStdMarshal(b *testing.B) {
	v := map[string]interface{}{"a": "x", "b": []interface{}{1, 2, 3}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = StdMarshalRecovering(v)
	}
}
