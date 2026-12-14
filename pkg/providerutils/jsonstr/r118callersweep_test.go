package jsonstr_test

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type r118csGoexit struct{}

func (r118csGoexit) MarshalJSON() ([]byte, error) { runtime.Goexit(); return nil, nil }

// Before Go 1.27, a marshaler that calls runtime.Goexit ends the goroutine it runs on (nothing
// can stop a Goexit, and an extra goroutine per marshal would cost every
// encode: round 118 measured +1000 allocations on SanitizeAnthropicSchema500).
// Every SDK goroutine that can reach a caller's value runs under
// guard.Go (or the equivalent of its slice), so there it is
// the fault of that goroutine's call; on the caller's own goroutine it ends the
// caller's goroutine, as in any Go code.
// On Go 1.27, recovering encoders can contain the same fault themselves.
func TestR118callersweepMarshalerGoexitIsTheGuardsFault(t *testing.T) {
	for name, f := range map[string]func(interface{}) ([]byte, error){"StdMarshalRecovering": jsonstr.StdMarshalRecovering, "Marshal": jsonstr.Marshal} {
		var got []*guard.Fault
		var encErr error
		var wg sync.WaitGroup
		wg.Add(1)
		guard.Go("marshal", func() { _, encErr = f(map[string]interface{}{"a": r118csGoexit{}}) }, func(f *guard.Fault) {
			got = append(got, f)
			wg.Done()
		})
		wg.Wait()
		if jsontag.StdV2 {
			var pe *jsonstr.MarshalPanicError
			if len(got) != 1 || got[0] != nil || !errors.As(encErr, &pe) || !strings.Contains(pe.Text, "runtime.Goexit") {
				t.Errorf("%s: encoder error %v, outer faults %v; want typed containment in the encoder", name, encErr, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0].Error(), "runtime.Goexit") {
			t.Errorf("%s: reports %v", name, got)
		}
	}
}
