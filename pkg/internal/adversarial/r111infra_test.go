package adversarial

import "testing"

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
