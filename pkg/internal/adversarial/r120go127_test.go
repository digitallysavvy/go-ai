package adversarial

import (
	"strings"
	"testing"
)

// Oracle and the result renderer meet a pointer loop as a cycle, on every Go
// release: Go 1.27's encoder would recurse until the stack is exhausted.
func TestR120go127OracleAndRenderMeetAPointerLoop(t *testing.T) {
	for _, name := range []string{"self-pointer", "named-self-pointer"} {
		kd, ok := KindByName(name)
		if !ok {
			t.Fatalf("no kind %q", name)
		}
		if got := Oracle(kd.Build()); got != VerdictCycle {
			t.Errorf("Oracle(%s) = %s, want cycle", name, got)
		}
		if got := render(kd.Build()); !strings.HasPrefix(got, "(unmarshalable ") {
			t.Errorf("render(%s) = %q", name, got)
		}
	}
}
