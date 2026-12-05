package faultcell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVictim is run only as a child of TestRunChildReportsAKilledChild.
func TestVictim(t *testing.T) {
	if os.Getenv(Env) == "" {
		t.Skip("child of TestRunChildReportsAKilledChild")
	}
	RunAll(t, []Cell{
		{Name: "panics", Run: func(t *testing.T) { panic("victim") }},
		{Name: "fine", Run: func(t *testing.T) {}},
	})
}

func TestRunChildReportsAKilledChild(t *testing.T) {
	if msg := runChild("TestVictim", "panics"); !strings.Contains(msg, "killed by an unrouted fault") {
		t.Fatalf("a panicking cell was reported as %q", msg)
	}
	if msg := runChild("TestVictim", "fine"); msg != "" {
		t.Fatalf("a passing cell was reported as %q", msg)
	}
	if msg := runChild("TestVictim", "missing"); msg == "" {
		t.Fatal("a missing cell passed")
	}
}

func TestFaultsCoverPanicAndGoexit(t *testing.T) {
	if len(Faults) != 4 {
		t.Fatalf("faults = %d", len(Faults))
	}
}

// Round 120: NoTerminalDefer sees a deferred CloseParts (plain, selector of a
// field, a literal) and accepts a body that only calls it outside a defer.
func TestR120mprovTerminalDeferDetector(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("bad.go", "package p\ntype S struct{}\nfunc (S) CloseParts() {}\nfunc run(s S) { defer s.CloseParts() }\n")
	write("bad2.go", "package p\nfunc run2(x struct{ s S }) { defer x.s.CloseParts() }\n")
	write("ok.go", "package p\nfunc run3(s S) { s.CloseParts() }\n")
	write("bad_test.go", "package p\nfunc run4(s S) { defer s.CloseParts() }\n")
	got, err := terminalDefers(dir)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v; want the two non-test defers", got, err)
	}
}
