package cycleguard

import (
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
