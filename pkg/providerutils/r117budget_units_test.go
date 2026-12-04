package providerutils

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r117budgetFirstPassUnits is the UnitsPer of the budget adapters of this
// package: the first Budget created (the JSONExceeds pre-pass, which decides
// whether the call is rejected) records exactly Units + wrap for an unshared
// value. Undercounting there would let a ladder through; overcounting would
// reject a plain tree. Later Budgets (cleaner, encoder, one per decoded
// Marshaler output) are checked to exist and to be non-negative only; r117budget
// shows they depend on the cleaned tree, not on Units.
func r117budgetFirstPassUnits(wrap int) func(r *adversarial.Recipe, w adversarial.Weights, U int, got []int) string {
	return func(r *adversarial.Recipe, w adversarial.Weights, U int, got []int) string {
		if len(got) == 0 {
			return "no Budget was created for an accepted value"
		}
		if got[0] != U+wrap {
			return fmt.Sprintf("the first pass recorded %d units, expected Units+%d = %d (all passes %v)", got[0], wrap, U+wrap, got)
		}
		return ""
	}
}

type r117budgetBig struct{}

func (r117budgetBig) MarshalJSON() ([]byte, error) {
	return []byte(`{"a":[1,2,3,4,5,6,7,8],"b":{"c":[1,2,3]}}`), nil
}

// TestR117budgetLaterPassesNotUnits: why only the first Budget has a unit
// model. A Marshaler value is one unit to the pre-pass; the encoder pass counts
// the tree its output decodes to, in a nested Budget, so the later totals are
// not a function of Units.
func TestR117budgetLaterPassesNotUnits(t *testing.T) {
	stop := cycleguard.TrackBudgetsForTest()
	if _, err := NormalizeOptionsJSONChecked(map[string]any{"v": r117budgetBig{}}); err != nil {
		t.Fatal(err)
	}
	bs := stop()
	if len(bs) < 3 {
		t.Fatalf("expected the pre-pass, the encoder and a nested Budget, got %d Budgets", len(bs))
	}
	if bs[0].Total() != 2 { // wrapper map + the Marshaler value
		t.Fatalf("pre-pass recorded %d, want 2", bs[0].Total())
	}
	later := 0
	for _, b := range bs[1:] {
		later += b.Total()
	}
	if later <= bs[0].Total() {
		t.Fatalf("later passes recorded %d, not more than the pre-pass %d: the Marshaler output is no longer counted", later, bs[0].Total())
	}
}
