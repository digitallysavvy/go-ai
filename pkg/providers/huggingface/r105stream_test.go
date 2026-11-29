package huggingface

import (
	"io"
	"runtime"
	"testing"
	"time"
)

func r105streamDrain(t *testing.T, next func() error) {
	t.Helper()
	for i := 0; i < 100000; i++ {
		if err := next(); err != nil {
			if err != io.EOF {
				t.Fatalf("stream ended with %v, want io.EOF", err)
			}
			return
		}
	}
	t.Fatal("stream did not end")
}

func r105streamWaitGoroutines(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: %d before, %d after", before, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Natural end: finish chunk, io.EOF, Err nil; Close after it and twice is
// harmless and Next stays at io.EOF.
func TestR105streamNaturalEndThenClose(t *testing.T) {
	pr, pw := io.Pipe()
	s := newHFStream(pr, nil, "huggingface")
	_ = pw.Close()
	r105streamDrain(t, func() error { _, err := s.Next(); return err })
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
}

// Early close before any read: stream-start is still delivered (it is queued
// state, not a read), then io.EOF; Err nil.
func TestR105streamEarlyClose(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := newHFStream(pr, nil, "huggingface")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r105streamDrain(t, func() error { _, err := s.Next(); return err })
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}

// Close unblocks a Next that is blocked on the body (the body is closed, not
// only a flag set) and leaves no goroutine behind.
func TestR105streamCloseUnblocksBlockedNext(t *testing.T) {
	before := runtime.NumGoroutine()
	pr, pw := io.Pipe()
	s := newHFStream(pr, nil, "huggingface")
	if _, err := s.Next(); err != nil { // stream-start
		t.Fatal(err)
	}
	res := make(chan error, 1)
	go func() { _, err := s.Next(); res <- err }()
	time.Sleep(50 * time.Millisecond) // let Next block on the body
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("blocked Next returned a chunk after Close")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Next stayed blocked after Close")
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
	_ = pw.Close()
	r105streamWaitGoroutines(t, before)
}
