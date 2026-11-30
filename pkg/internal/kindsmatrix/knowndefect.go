package kindsmatrix

import (
	"os"
	"testing"
	"time"
)

// KnownDefectHang is a named skip for a defect found by a matrix that cannot
// be a kind of an entry (a type-level or non-walker pointer loop). It skips
// with the defect id unless TH_RUN_KNOWN_DEFECTS is set; with it, f must return
// within five seconds or the test fails by name (the goroutine of a hang keeps
// spinning until the test binary exits, so run it alone). Delete the skip when
// the defect is fixed.
func KnownDefectHang(t *testing.T, id string, f func()) {
	t.Helper()
	if os.Getenv("TH_RUN_KNOWN_DEFECTS") == "" {
		t.Skipf("known defect: %s, see cr-th-H1.md (set TH_RUN_KNOWN_DEFECTS=1 to run the repro)", id)
	}
	MustReturn(t, id, f)
}

// MustReturn runs f and fails the test, naming id, when f does not return
// within five seconds (the goroutine of a hang keeps spinning until the test
// binary exits). It is what a closed KnownDefectHang becomes.
func MustReturn(t *testing.T, id string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the call did not return within 5 s (hang)", id)
	}
}
