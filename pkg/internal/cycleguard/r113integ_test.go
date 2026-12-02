package cycleguard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// SharedRepeats is 0 for a tree of any size, counts the repeats of a shared
// container, and still finds a ladder after a large plain sibling (the walk
// does not stop on the size of the plain part).
func TestR113integSharedRepeats(t *testing.T) {
	big := make([]interface{}, 100000)
	for i := range big {
		big[i] = map[string]interface{}{"k": i}
	}
	if n := SharedRepeats(map[string]interface{}{"big": big}, 10); n != 0 {
		t.Fatalf("plain tree: %d repeats, want 0", n)
	}
	shared := map[string]interface{}{"x": 1, "y": 2}
	if n := SharedRepeats([]interface{}{shared, shared, shared}, 100); n != 6 {
		t.Fatalf("one map (3 values) reached 3 times: %d repeats, want 6", n)
	}
	for _, l := range adversarial.Ladders {
		if n := SharedRepeats([]interface{}{big, l.Build(60)}, 1000); n != 1001 {
			t.Errorf("%s ladder of 60 after a plain sibling: %d, want saturated 1001", l.Name, n)
		}
	}
	if n := SharedRepeats(nil, 5); n != 0 {
		t.Fatalf("nil: %d", n)
	}
}

type r113integStringerMap map[string]interface{}

func (r113integStringerMap) String() string { return "stringer" }

type r113integHolder struct {
	inner r113integStringerMap // unexported: fmt cannot call String on it and walks the map
}

// fmt does not call String on a value it cannot Interface (an unexported
// field), it walks it: a self-containing map there must still be a cycle for
// Sprint (kills the leaf mutant `!rv.IsValid() || !rv.CanInterface()` -> &&,
// which made such a field a leaf).
func TestR113integUnexportedStringerFieldIsWalked(t *testing.T) {
	m := r113integStringerMap{}
	m["self"] = m
	got := Sprint(r113integHolder{inner: m})
	if !strings.HasPrefix(got, "[circular") {
		t.Fatalf("Sprint = %q, want the circular text", got)
	}
	// An exported Stringer field is printed through String: not walked.
	type exported struct{ Inner r113integStringerMap }
	if got := Sprint(exported{Inner: m}); got != "{stringer}" {
		t.Fatalf("exported Stringer field: %q", got)
	}
}

type r113integPtrMarshal struct{ M map[string]interface{} }

func (*r113integPtrMarshal) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }

// encoding/json calls a pointer-receiver marshaler only on an addressable
// value; a map value is not addressable, so json walks its fields and meets
// the cycle (kills the leaf mutant `t.Kind() != Pointer && rv.CanAddr()` ->
// ||). Through a pointer the marshaler is called and nothing is walked.
func TestR113integPointerMarshalerOnMapValueIsWalked(t *testing.T) {
	m := map[string]interface{}{}
	m["self"] = m
	v := map[string]r113integPtrMarshal{"k": {M: m}}
	if _, err := json.Marshal(v); err == nil {
		t.Fatal("encoding/json accepted the cycle: the premise of the test changed")
	}
	if !HasCycle(v) {
		t.Fatal("HasCycle missed the cycle below a non-addressable value with a pointer-receiver marshaler")
	}
	if HasCycle(map[string]*r113integPtrMarshal{"k": {M: m}}) {
		t.Fatal("a pointer with a marshaler is a leaf for encoding/json")
	}
}

// Leave of a ref that is not on the path (a second Leave) is a no-op.
func TestR113integLeaveTwiceIsANoOp(t *testing.T) {
	p := New()
	a, b := map[string]interface{}{"a": 1}, map[string]interface{}{"b": 1}
	ra, _ := p.Enter(a)
	rb, _ := p.Enter(b)
	p.Leave(ra) // not the top: removed from the middle
	p.Leave(ra) // not on the path at all
	if p.Depth() != 1 {
		t.Fatalf("depth %d, want 1", p.Depth())
	}
	p.Leave(rb)
	p.Leave(rb)
	if p.Depth() != 0 {
		t.Fatalf("depth %d, want 0", p.Depth())
	}
}
