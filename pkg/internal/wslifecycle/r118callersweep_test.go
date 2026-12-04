package wslifecycle

import "testing"

// Round 118: the source faults the sweep added are cells of every stream run.
func TestR118callersweepCellsIncludeSourceFaults(t *testing.T) {
	have := map[string]bool{}
	for _, c := range cells(Options{}) {
		have[c.name] = true
	}
	for _, n := range []string{"peer/source-goexits", "peer/source-cancel-panics", "peer/source-cancel-goexits", "peer/source-panics"} {
		if !have[n] {
			t.Errorf("cell %s missing", n)
		}
	}
}
