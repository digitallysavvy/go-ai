package ai

import (
	"bytes"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Ruling 43: the canonical writers of tool approval signatures and tool
// fingerprints reject a ladder (level k holds level k-1 twice) after work of
// the order of the budget's probe, not after spending the whole limit: a
// re-visited container that was written cleanly is charged from the
// platform-1 memo (cycleguard.Budget.Reuse / Remember).
func TestV060core13CanonicalWritersRejectLaddersCheaply(t *testing.T) {
	_, probe := cycleguard.WorkLimits()
	bound := 4*probe + 64*40
	writers := map[string]func(*bytes.Buffer, interface{}, *cycleguard.Path, *cycleguard.Budget) error{
		"writeCanonicalJSON":        writeCanonicalJSON,
		"writeFingerprintCanonical": writeFingerprintCanonical,
	}
	for _, l := range adversarial.Ladders {
		for name, write := range writers {
			stop := cycleguard.TrackBudgetsForTest()
			var buf bytes.Buffer
			err := write(&buf, l.Build(40), cycleguard.New(), newCanonicalBudget())
			steps := 0
			for _, b := range stop() {
				steps += b.Steps()
			}
			if !errors.Is(err, errCanonicalJSONTooLarge) {
				t.Fatalf("%s %s: err %v, want errCanonicalJSONTooLarge", l.Name, name, err)
			}
			if steps > bound {
				t.Errorf("%s %s: %d values visited to reject the ladder, want at most %d", l.Name, name, steps, bound)
			}
		}
	}
}

// Differential check: a value with shared containers that fits the budget
// gives the same bytes with the memo as the plain walk it replaces.
func TestV060core13CanonicalWritersSharedValueUnchanged(t *testing.T) {
	leaf := map[string]interface{}{"k": []interface{}{1.5, "s", nil, true}}
	var v interface{} = leaf
	for i := 0; i < 8; i++ {
		v = map[string]interface{}{"a": v, "b": []interface{}{v, v}}
	}
	for name, write := range map[string]func(*bytes.Buffer, interface{}, *cycleguard.Path, *cycleguard.Budget) error{
		"writeCanonicalJSON":        writeCanonicalJSON,
		"writeFingerprintCanonical": writeFingerprintCanonical,
	} {
		var withBudget, without bytes.Buffer
		if err := write(&withBudget, v, cycleguard.New(), newCanonicalBudget()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := write(&without, v, cycleguard.New(), nil); err != nil {
			t.Fatalf("%s without budget: %v", name, err)
		}
		if !bytes.Equal(withBudget.Bytes(), without.Bytes()) || withBudget.Len() == 0 {
			t.Fatalf("%s: memo output differs from the plain walk (%d vs %d bytes)", name, withBudget.Len(), without.Len())
		}
	}
}
