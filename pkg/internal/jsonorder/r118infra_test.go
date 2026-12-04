package jsonorder

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Round 118: the memoized-box conversion of the non-finite walk (round 117)
// and ToJSONValue over the limit. A pointer shared between interface-typed
// places of different interface types is converted, not re-used with the first
// place's type (that panicked at the second place); over the work limit the call
// returns (no panic).

type r118jIface interface{ R118Marker() }
type r118jT struct {
	F    float64
	Keep string
}

func (*r118jT) R118Marker()    {}
func (*r118jT) String() string { return "t" }
func (*r118jT) Error() string  { return "t" }

type r118jOuter struct {
	A any
	B r118jIface
	C fmt.Stringer
	D error
	E []any
	M map[string]r118jIface
}

// r118jV is a value type bigger than a word: an interface holding it points at
// a box, and converting that interface to another interface type shares the box.
type r118jV struct {
	F    float64
	Keep string
	Live any // a live interface member: the box has an identity (cycleguard boxIdentity)
}

func (r118jV) R118Marker()    {}
func (r118jV) String() string { return "v" }
func (r118jV) Error() string  { return "v" }

func TestR118infraSharedValueBoxAcrossInterfaceTypes(t *testing.T) {
	defer cycleguard.SetCopiesAfterForTest(0)()
	for _, f := range []float64{math.NaN(), math.Inf(1), 1.5} {
		var a any = r118jV{F: f, Keep: "k", Live: []any{1}}
		b := a.(r118jIface) // same box as a
		c := a.(fmt.Stringer)
		d := a.(error)
		outers := map[string]any{
			"struct":     r118jOuter{A: a, B: b, C: c, D: d, E: []any{a, b, c, d}, M: map[string]r118jIface{"x": b, "y": b}},
			"reordered":  r118jOuter{D: d, C: c, B: b, A: a},
			"slice":      []any{r118jOuter{A: a, B: b}, r118jOuter{B: b, A: a}, c, d},
			"map":        map[string]any{"a": a, "o": r118jOuter{B: b, D: d}},
			"ptr-struct": &r118jOuter{B: b, C: c, D: d, A: a},
		}
		for name, v := range outers {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s / %v: ToJSONValue panicked: %v", name, f, r)
					}
				}()
				if f != 1.5 {
					// the struct walk itself, whose memo keeps one copy of a shared box
					if out, ok := nullNonFiniteViaSentinel(v); !ok || out == nil {
						t.Errorf("%s / %v: the sentinel walk failed (ok=%v)", name, f, ok)
					}
				}
				out := ToJSONValue(v)
				if _, err := json.Marshal(out); err != nil {
					t.Errorf("%s / %v: result does not marshal: %v", name, f, err)
				}
				if f == 1.5 {
					return
				}
				if out == nil {
					t.Errorf("%s / %v: the non-finite retry gave nil", name, f)
				}
			}()
		}
	}
}

func TestR118infraSharedBoxAcrossInterfaceTypes(t *testing.T) {
	// the memo starts at the first container (production: after 65,536 visits)
	defer cycleguard.SetCopiesAfterForTest(0)()
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1.5} {
		shared := &r118jT{F: f, Keep: "k"}
		outers := map[string]any{
			"struct": r118jOuter{A: shared, B: shared, C: shared, D: shared, E: []any{shared, shared}, M: map[string]r118jIface{"x": shared}},
			"ptr":    &r118jOuter{D: shared, C: shared, B: shared, A: shared},
			"slice":  []any{r118jOuter{A: shared, B: shared}, r118jOuter{B: shared, A: shared}},
			"map":    map[string]any{"a": shared, "o": r118jOuter{B: shared, D: shared}},
		}
		for name, v := range outers {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s / %v: ToJSONValue panicked: %v", name, f, r)
					}
				}()
				out := ToJSONValue(v)
				if _, err := json.Marshal(out); err != nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
					t.Errorf("%s / %v: result does not marshal: %v", name, f, err)
				}
			}()
		}
	}
}

func TestR118infraToJSONValueOverTheLimitReturns(t *testing.T) {
	restore := cycleguard.SetWorkLimitForTest(256)
	defer restore()
	ladder := func(depth int, leaf any) any {
		cur := leaf
		for i := 0; i < depth; i++ {
			cur = []any{cur, cur}
		}
		return cur
	}
	nan := &r118jT{F: math.NaN()}
	values := map[string]any{
		"ladder-any":      ladder(30, "x"),
		"ladder-struct":   ladder(30, r118jOuter{A: nan, B: nan}),
		"ladder-in-map":   map[string]any{"l": ladder(30, nan), "n": 1.5},
		"ladder-in-ptr":   &r118jOuter{E: ladder(30, nan).([]any)},
		"ladder-of-boxes": ladder(25, &r118jOuter{A: nan, B: nan, D: nan, C: nan}),
	}
	for name, v := range values {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: ToJSONValue panicked over the limit: %v", name, r)
				}
			}()
			_ = ToJSONValue(v)
		}()
	}
}
