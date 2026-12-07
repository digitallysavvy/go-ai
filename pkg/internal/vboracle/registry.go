package vboracle

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// RegistryRungs are the ladder kinds run at every registered entry point.
var RegistryRungs = []string{"map", "slice", "ptrN2", "boxN2", "arr2", "tmap", "sliceN2", "emb", "anon", "mapAny", "tagged", "gen", "mapN2", "boxMaps"}

// RunRegistryLadders calls every entry the test binary registered with a
// ladder of depth 40 (2^40 paths) of each rung kind. A call that does not end
// within the guard (a diagnostic only: the verdict of the test is "did not
// finish", never a timing) is reported with the rung that hung; the goroutine
// is left behind. An entry that finishes is not asserted anything else: a
// rejection, an error and an acceptance by a memo are all bounded work.
func RunRegistryLadders(t *testing.T, guard time.Duration, setLimit func(int) func(), known map[string]string) {
	t.Helper()
	// a small injected limit: an entry with a budget rejects a ladder after a few
	// thousand units, so only an entry that expands every path is slow
	defer setLimit(1000)()
	for _, e := range adversarial.Entries() {
		if e.Name == "" || e.Call == nil {
			continue
		}
		if why, ok := known[e.Name]; ok {
			t.Logf("%s: skipped, known: %s", e.Name, why)
			continue
		}
		hung := ""
		for _, rung := range RegistryRungs {
			v := Ladder(rung, 40, 2)
			done := make(chan any, 1)
			go func() {
				defer func() { done <- recover() }()
				_, _ = e.Call(v)
			}()
			select {
			case r := <-done:
				_ = r // a panic is not this test's business (the matrix has it)
			case <-time.After(guard):
				hung = rung
			}
			if hung != "" {
				break
			}
		}
		if hung != "" {
			t.Errorf("%s: ladder %q of depth 40 did not finish within the guard", e.Name, hung)
		} else {
			t.Logf("%s: all rungs finished", e.Name)
		}
	}
}
