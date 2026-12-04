package faultcell

import (
	"os"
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
