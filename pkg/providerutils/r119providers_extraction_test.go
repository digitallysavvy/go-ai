package providerutils

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 119: partial results. With N field groups of which a subset faults (an
// error, a panic, a runtime.Goexit of the caller's model), several groups: the
// call returns that fault as its error and no result. One group: the call runs
// on the caller's goroutine (no goroutine of the SDK is involved), so an error
// is returned and a panic or Goexit of the model propagates as it does for any
// Go call.
func TestR119providersExtractionGroupFaults(t *testing.T) {
	fields, order := portcarryMany() // 40 fields
	cells := 0
	for _, groups := range []int{1, 2, 3, 4, 5} {
		per := (40 + groups - 1) / groups
		for mask := 1; mask < 1<<groups; mask++ {
			for _, kind := range []string{"error", "panic", "goexit"} {
				cells++
				var calls atomic.Int64
				s := portcarryNew(t, &per, func(ctx context.Context, g *provider.GenerateOptions) (*types.GenerateResult, error) {
					n := int(calls.Add(1)) - 1
					_ = n
					// which group: by the first field of the prompt's schema keys
					idx := r119groupOf(g, per)
					if mask&(1<<idx) != 0 {
						switch kind {
						case "error":
							return nil, fmt.Errorf("model error in group %d", idx)
						case "panic":
							panic(fmt.Sprintf("model panic in group %d", idx))
						default:
							runtime.Goexit()
						}
					}
					return portcarryRespond(g), nil
				})
				o := portcarryOptions()
				o.Fields, o.FieldOrder = fields, order
				var res *provider.ExtractionResult
				var err error
				var panicked interface{}
				finished := make(chan bool, 1)
				go func() {
					ok := false
					defer func() { finished <- ok }()
					defer func() { panicked = recover() }()
					res, err = s.model.DoExtract(context.Background(), o)
					ok = true
				}()
				ok := <-finished
				label := fmt.Sprintf("groups=%d mask=%b %s", groups, mask, kind)
				if groups == 1 {
					switch kind {
					case "error":
						if !ok || err == nil || res != nil {
							t.Fatalf("%s: res=%v err=%v", label, res, err)
						}
					case "panic":
						if panicked == nil {
							t.Fatalf("%s: the panic did not reach the caller", label)
						}
					default:
						if ok {
							t.Fatalf("%s: the call returned after Goexit", label)
						}
					}
					continue
				}
				if !ok || panicked != nil {
					t.Fatalf("%s: the fault reached the caller (ok=%v panic=%v)", label, ok, panicked)
				}
				if err == nil || res != nil {
					t.Fatalf("%s: partial result presented as complete: res=%v err=%v", label, res != nil, err)
				}
				var f *guard.Fault
				if kind == "error" {
					if errors.As(err, &f) {
						t.Fatalf("%s: an ordinary error reported as a fault: %v", label, err)
					}
				} else if !errors.As(err, &f) || (f.Kind == guard.Goexit) != (kind == "goexit") {
					t.Fatalf("%s: err = %v", label, err)
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}

// r119groupOf finds the group of a call from the field ids in its prompt.
func r119groupOf(g *provider.GenerateOptions, per int) int {
	h := g.Prompt.Messages[0].Content[0].(types.TextContent).Text
	// the first field of the group is "price <k*per>"
	var first = 1 << 30
	for i := 0; i < 40; i++ {
		if containsID(h, fmt.Sprintf("\"price %d\"", i)) && i < first {
			first = i
		}
	}
	return first / per
}

func containsID(h, id string) bool {
	for i := 0; i+len(id) <= len(h); i++ {
		if h[i:i+len(id)] == id {
			return true
		}
	}
	return false
}
