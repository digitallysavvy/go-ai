package gosnap

import (
	"testing"
	"time"
)

func TestSettledSeesAStartedLeakAndItsEnd(t *testing.T) {
	s := Take()
	stop := make(chan struct{})
	go func() { <-stop }()
	if left := s.Wait(100 * time.Millisecond); len(left) != 1 {
		t.Fatalf("left = %d, want the one goroutine this test started", len(left))
	}
	close(stop)
	if left := s.Wait(5 * time.Second); len(left) != 0 {
		t.Fatalf("still left after it ended: %v", left)
	}
}

func TestSettledIgnoresGoroutinesFromBeforeTheSnapshot(t *testing.T) {
	stop := make(chan struct{})
	defer close(stop)
	go func() { <-stop }()
	s := Take()
	if left := s.Started(); len(left) != 0 {
		t.Fatalf("an older goroutine counted: %v", left)
	}
}

func TestGoroutineStartedByAGoroutineOfTheTestCounts(t *testing.T) {
	s := Take()
	stop := make(chan struct{})
	go func() { go func() { <-stop }() }()
	if left := s.Wait(100 * time.Millisecond); len(left) != 1 {
		t.Fatalf("left = %d, want 1 grandchild goroutine", len(left))
	}
	close(stop)
	s.Settled(t)
}
