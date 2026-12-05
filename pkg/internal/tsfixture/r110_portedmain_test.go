package tsfixture

import (
	"flag"
	"testing"
)

// r110stale returns the mark map of a package whose only mark is stale: no
// replayed assertion matches it.
func r110stale() map[string]string {
	return map[string]string{PortedKey("r110 stale test", "expr", "toBe"): "TestR110Elsewhere"}
}

func r110setFlag(t *testing.T, name, value string) {
	t.Helper()
	f := flag.Lookup(name)
	if f == nil {
		t.Skipf("flag %s not defined by this go version", name)
	}
	old := f.Value.String()
	if err := flag.Set(name, value); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = flag.Set(name, old) })
}

// A full run still detects a stale hand-port mark; a -list, -fuzz, -run or
// -skip run checks nothing; a failed run keeps its own exit code.
func TestR110PortedChecksStaleMarkOnFullRunOnly(t *testing.T) {
	// This test runs under -run itself: look at a full run by clearing the
	// filters for the duration (restored by the cleanups).
	for _, name := range []string{"test.list", "test.fuzz", "test.run", "test.skip"} {
		r110setFlag(t, name, "")
	}
	if got := portedChecks(0, r110stale()); got != 1 {
		t.Fatalf("a full run with a stale mark exits %d, want 1", got)
	}
	if got := portedChecks(0, map[string]string{}); got != 0 {
		t.Fatalf("no marks exits %d, want 0", got)
	}
	if got := portedChecks(3, r110stale()); got != 3 {
		t.Fatalf("a failed run exits %d, want its own code 3", got)
	}
	for _, name := range []string{"test.list", "test.fuzz", "test.run", "test.skip"} {
		t.Run(name, func(t *testing.T) {
			r110setFlag(t, name, "^X$")
			if got := portedChecks(0, r110stale()); got != 0 {
				t.Errorf("-%s run exits %d, want 0 (partial run checks nothing)", name, got)
			}
		})
	}
	if got := portedChecks(0, r110stale()); got != 1 {
		t.Errorf("after the flags are cleared a stale mark exits %d, want 1", got)
	}
}
