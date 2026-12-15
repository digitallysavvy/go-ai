package cycleguard

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// Marshalers listed in the table of looked-through marshalers (reentrant.go).
// The real table names the SDK types; these test types are added to it before
// any test runs (init: the table is read by tests that run in parallel).
type r122Holder struct {
	Name string `json:"name"`
	Data any    `json:"data"`
	Skip any    `json:"-"` // a marshaler may write a field the encoder alone would skip
}

func (h r122Holder) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

type r122Private struct {
	N    int
	data any
}

func (p *r122Private) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

type r122Embeds struct {
	r122Holder
	X int
}

// not listed: a caller's own marshaler stays a leaf
type r122Foreign struct{ Data any }

func (f r122Foreign) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

func init() {
	reentrantMarshalers[typeName(reflect.TypeFor[r122Holder]())] = reentrantFields
	reentrantMarshalers[typeName(reflect.TypeFor[r122Private]())] = reentrantAll
}

func isCycle(err error) bool {
	var uv *json.UnsupportedValueError
	return errors.As(err, &uv) || errors.Is(err, ErrCycle)
}

func TestR122CycleThroughListedMarshaler(t *testing.T) {
	h := &r122Holder{}
	h.Data = map[string]any{"back": h}
	skip := &r122Holder{}
	skip.Skip = []any{skip}
	priv := &r122Private{}
	priv.data = map[string]any{"back": priv}
	emb := &r122Embeds{}
	emb.Data = []any{emb}
	inList := []any{&r122Holder{Data: map[string]any{"k": 1}}}
	inList[0].(*r122Holder).Data.(map[string]any)["list"] = inList
	for name, v := range map[string]any{
		"pointer":       h,
		"value in any":  map[string]any{"x": *h},
		"json-skipped":  skip,
		"unexported":    priv,
		"embedded":      emb,
		"through slice": inList,
	} {
		for fn, check := range map[string]func(any) error{"FindJSONLoop": FindJSONLoop, "CheckEncode": CheckEncode, "Check": Check} {
			if err := check(v); !isCycle(err) {
				t.Errorf("%s via %s: got %v, want the cycle error", name, fn, err)
			}
		}
	}
}

func TestR122UnlistedMarshalerStaysALeaf(t *testing.T) {
	f := &r122Foreign{}
	f.Data = map[string]any{"back": f}
	if err := FindJSONLoop(f); err != nil {
		t.Fatalf("a marshaler of a caller's type is a leaf: got %v", err)
	}
	if err := CheckEncode(f); err != nil {
		t.Fatalf("CheckEncode: got %v", err)
	}
}

// A value both encoders write is not rejected: the same sub-value twice (a
// DAG), a marshaler without data, a nil pointer.
func TestR122NoFalsePositive(t *testing.T) {
	shared := map[string]any{"k": []any{1, "two"}}
	h := &r122Holder{Data: shared, Skip: shared}
	for name, v := range map[string]any{
		"dag":           []any{h, h, &r122Holder{Data: shared}, map[string]any{"s": shared}},
		"empty":         &r122Holder{},
		"nil pointer":   (*r122Holder)(nil),
		"private":       &r122Private{N: 1, data: shared},
		"embedded":      &r122Embeds{r122Holder: r122Holder{Data: shared}},
		"holder in map": map[string]any{"a": h, "b": h},
	} {
		if err := FindJSONLoop(v); err != nil {
			t.Errorf("%s: FindJSONLoop %v", name, err)
		}
		if err := CheckEncode(v); err != nil {
			t.Errorf("%s: CheckEncode %v", name, err)
		}
	}
}

// One depth bound over the whole value, marshalers included.
func TestR122DepthBoundCountsThroughMarshalers(t *testing.T) {
	var cur any
	for i := 0; i < 3*MaxDepth; i++ {
		cur = &r122Holder{Data: map[string]any{"next": cur}}
	}
	if err := FindJSONLoop(cur); !errors.Is(err, ErrTooDeep) {
		t.Fatalf("a chain of %d marshalers: got %v, want ErrTooDeep", 3*MaxDepth, err)
	}
	cur = nil
	for i := 0; i < MaxDepth/8; i++ {
		cur = &r122Holder{Data: map[string]any{"next": cur}}
	}
	if err := FindJSONLoop(cur); err != nil {
		t.Fatalf("a chain within the bound: got %v", err)
	}
}

// reentrantReach: the walk runs on every release for a value that can hold a
// listed marshaler, and is skipped for a record that cannot.
func TestR122ReachGate(t *testing.T) {
	type plain struct {
		A string
		B []int
		C map[string]string
	}
	for name, c := range map[string]struct {
		t    reflect.Type
		want bool
	}{
		"plain record":    {reflect.TypeFor[plain](), false},
		"nil type":        {nil, false},
		"listed":          {reflect.TypeFor[r122Holder](), true},
		"pointer listed":  {reflect.TypeFor[*r122Holder](), true},
		"slice of listed": {reflect.TypeFor[[]r122Holder](), true},
		"interface":       {reflect.TypeFor[map[string]any](), true},
		"embeds listed":   {reflect.TypeFor[r122Embeds](), true},
		"foreign leaf":    {reflect.TypeFor[r122Foreign](), false},
	} {
		if got := reentrantReach(c.t); got != c.want {
			t.Errorf("%s: reentrantReach = %v, want %v", name, got, c.want)
		}
	}
	if err := CheckEncode(plain{A: "x"}); err != nil {
		t.Fatal(err)
	}
}

type r122Node struct {
	Next *r122Node
	X    any
}

// The gate that decides whether the walk runs on Go 1.26 never skips a value
// it cannot judge: a loop, a deep chain or a large value answers "walk it".
func TestR122HoldsListedIsBounded(t *testing.T) {
	loop := &r122Node{}
	loop.Next = loop
	var chain *r122Node
	for i := 0; i < 1000; i++ {
		chain = &r122Node{Next: chain}
	}
	wide := make([]any, 0, 3*fastScanBudget)
	for i := 0; i < 3*fastScanBudget; i++ {
		wide = append(wide, &r122Node{})
	}
	for name, c := range map[string]struct {
		v    any
		want bool
	}{
		"loop":           {loop, true},
		"deep chain":     {chain, true},
		"wide":           {wide, true},
		"holder":         {&r122Holder{}, true},
		"holder in list": {[]any{1, &r122Holder{}}, true},
		"plain node":     {&r122Node{X: map[string]any{"a": 1}}, false},
		"foreign leaf":   {&r122Foreign{}, false},
		"json shaped":    {map[string]any{"a": []any{1, "x"}}, false},
	} {
		if got := holdsListed(c.v); got != c.want {
			t.Errorf("%s: holdsListed = %v, want %v", name, got, c.want)
		}
	}
	if err := CheckEncode(loop); !isCycle(err) {
		t.Errorf("a loop of pointers: CheckEncode = %v, want the cycle error", err)
	}
}
