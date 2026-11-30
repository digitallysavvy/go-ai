package adversarial

import (
	"strings"
	"testing"
)

// The child prints a TIME line after each finished kind (for the
// ADVERSARIAL_PROFILE listing); the parent's reading of the outcomes must not
// change because of it.
func TestR111infraTimeLinesDoNotChangeTheOutcomes(t *testing.T) {
	out := marker + "BEGIN|a\n" + marker + "TIME|a|12\n" + marker + "END|a|{}\n" +
		marker + "BEGIN|b\n" + marker + "TIME|b|3\n" + marker + "END|b|{}\n"
	done, crash, err := interpretChild("e.F", []string{"a", "b"}, out, nil, nil, RunOptions{})
	if err != nil || crash != nil || len(done) != 2 {
		t.Fatalf("done=%v crash=%v err=%v", done, crash, err)
	}
}

// Vacuity (R111): an entry whose every kind is skipped ran nothing; Run says so.
func TestR111infraEntryWithNoKindToRunFails(t *testing.T) {
	e := Entry{Name: "selftest/allskipped.F", Kinds: []string{"ordinary-object"}, OnCycle: CycleTerminates,
		Skip: map[string]string{"ordinary-object": "skipped for the test"},
		Call: func(v any) (any, error) { return v, nil }}
	if _, err := Run(e, RunOptions{}); err == nil || !strings.Contains(err.Error(), "runs no kind") {
		t.Fatalf("an entry with every kind skipped passed: %v", err)
	}
}
