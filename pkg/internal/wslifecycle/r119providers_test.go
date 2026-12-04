package wslifecycle

import "testing"

// Round 119: a stream that finishes, then ends its run goroutine in the source's
// Cancel, is a cell of every stream run that has a done frame.
func TestR119providersCellsIncludeFinishThenCancelGoexit(t *testing.T) {
	found := false
	for _, c := range cells(Options{DoneFrame: `{"type":"done"}`}) {
		if c.name == "peer/done-frame-then-source-cancel-goexits" && c.src == "cancel-goexit" && c.consume {
			found = true
		}
	}
	if !found {
		t.Fatal("cell missing")
	}
}
