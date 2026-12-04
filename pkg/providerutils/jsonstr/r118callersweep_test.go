package jsonstr_test

import (
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type r118csGoexit struct{}

func (r118csGoexit) MarshalJSON() ([]byte, error) { runtime.Goexit(); return nil, nil }

// A marshaler that calls runtime.Goexit ends the goroutine it runs on (nothing
// can stop a Goexit, and an extra goroutine per marshal would cost every
// encode: round 118 measured +1000 allocations on SanitizeAnthropicSchema500).
// Every SDK goroutine that can reach a caller's value runs under
// providerutils.RunGuarded (or the equivalent of its slice), so there it is
// the fault of that goroutine's call; on the caller's own goroutine it ends the
// caller's goroutine, as in any Go code.
func TestR118callersweepMarshalerGoexitIsTheGuardsFault(t *testing.T) {
	for name, f := range map[string]func(interface{}) ([]byte, error){"StdMarshalRecovering": jsonstr.StdMarshalRecovering, "Marshal": jsonstr.Marshal} {
		var got []error
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			providerutils.RunGuarded("marshal", func() { _, _ = f(map[string]interface{}{"a": r118csGoexit{}}) }, func(err error) { got = append(got, err) })
		}()
		wg.Wait()
		if len(got) != 1 || !strings.Contains(got[0].Error(), "runtime.Goexit") {
			t.Errorf("%s: reports %v", name, got)
		}
	}
}
