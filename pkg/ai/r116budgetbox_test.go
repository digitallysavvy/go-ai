package ai

import (
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Boxed values (round 116, M1) in the walkers of this package that are not
// budgeted but keep a memo of finished containers (cycleguard.Done): the memo
// keys on the box of a struct or array value an interface holds, or a value that
// holds one box twice at every level is walked once per path.

type r116budgetboxRung struct{ A, B any }

func r116budgetboxLadder(depth int) any {
	var cur any = 1.5
	for i := 0; i < depth; i++ {
		cur = r116budgetboxRung{cur, cur}
	}
	return cur
}

func TestR116budgetboxUIValueHasNonFiniteIsLinear(t *testing.T) {
	path := cycleguard.New()
	done := make(chan bool, 1)
	go func() { done <- uiValueHasNonFinite(reflect.ValueOf(r116budgetboxLadder(200)), 0, path) }()
	// the walk has no step counter: a walk that does not end is reported after a
	// generous wall time (a linear walk of 200 boxes takes microseconds)
	select {
	case found := <-done:
		if found {
			t.Errorf("a finite ladder reported a non-finite number")
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("uiValueHasNonFinite did not end on a ladder of 200 boxed values: the memo does not see the box")
	}
	// the memo recorded the distinct boxes only
	if n := path.Done().Len(); n > 400 {
		t.Errorf("the memo holds %d entries for 200 distinct boxes", n)
	}
}
