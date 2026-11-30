package adversarial

import (
	"errors"
	"strings"
	"testing"
)

// A child that finished every kind and then failed (the race detector fails
// the test at exit with status 66; a goroutine can die after the last kind)
// is not a pass: the runner reported success with the kinds' outcomes.
func TestR109coreChildFailingAfterEveryKindIsAnError(t *testing.T) {
	out := "ADVERSARIAL|BEGIN|a\nADVERSARIAL|END|a|{}\nADVERSARIAL|BEGIN|b\nADVERSARIAL|END|b|{}\n" +
		"==================\nWARNING: DATA RACE\n"
	fail := errors.New("exit status 66")

	done, crash, err := interpretChild("e.F", []string{"a", "b"}, out, fail, nil, RunOptions{})
	if err == nil || !strings.Contains(err.Error(), "DATA RACE") || crash != nil || len(done) != 2 {
		t.Fatalf("failing child after its last kind: done=%d crash=%v err=%v; want an error carrying the output", len(done), crash, err)
	}

	// The same output from a child that exited cleanly is a pass.
	if _, _, err := interpretChild("e.F", []string{"a", "b"}, out, nil, nil, RunOptions{}); err != nil {
		t.Fatalf("clean child: %v", err)
	}

	// A crash inside a kind is still attributed to it, not turned into an error.
	crashed := "ADVERSARIAL|BEGIN|a\nADVERSARIAL|END|a|{}\nADVERSARIAL|BEGIN|b\nfatal error: stack overflow\n"
	_, crash, err = interpretChild("e.F", []string{"a", "b"}, crashed, fail, nil, RunOptions{})
	if err != nil || crash == nil || crash.Kind != "b" || crash.Reason != "stack overflow" {
		t.Fatalf("crash in kind b: crash=%+v err=%v", crash, err)
	}

	// A failure before the first kind is an error too.
	if _, _, err := interpretChild("e.F", []string{"a"}, "FAIL\n", fail, nil, RunOptions{}); err == nil {
		t.Fatal("child failing before its first kind reported no error")
	}
}
