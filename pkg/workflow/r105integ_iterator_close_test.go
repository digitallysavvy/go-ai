package workflow

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR105integIteratorCloseWhileNextRuns closes a StreamTextIterator from the
// test goroutine while another goroutine is still calling Next. Under -race
// this failed while Close wrote a plain bool that Next reads.
func TestR105integIteratorCloseWhileNextRuns(t *testing.T) {
	steps := make([]types.StepResult, 10000)
	it := NewStreamTextIterator(steps)
	first := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		signalled := false
		for {
			if _, err := it.Next(context.Background()); err != nil {
				break
			}
			if !signalled {
				signalled = true
				close(first)
			}
		}
		if !signalled {
			close(first)
		}
	}()
	<-first
	_ = it.Close()
	<-done
	if _, err := it.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
}

// TestR105integIteratorCloseWakesWaitingNext: a Next waiting on a live channel
// that never delivers returns io.EOF once Close is called from another
// goroutine (before, only ctx could end it), with a nil and a non-nil ctx.
func TestR105integIteratorCloseWakesWaitingNext(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"background ctx", context.Background()}, {"nil ctx", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			ch := make(chan types.StepResult)
			it := NewStreamTextIteratorFromChannel(ch)
			got := make(chan error, 1)
			go func() {
				_, err := it.Next(tc.ctx) //nolint:staticcheck // nil ctx is accepted by Next
				got <- err
			}()
			time.Sleep(20 * time.Millisecond)
			if err := it.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-got:
				if !errors.Is(err, io.EOF) {
					t.Fatalf("Next = %v, want io.EOF", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Close did not wake the waiting Next")
			}
			if err := it.Close(); err != nil {
				t.Fatalf("second Close = %v, want nil", err)
			}
		})
	}
}

// TestR105integIteratorStillDelivers: the live and slice iterators still
// deliver every step and then io.EOF when nobody closes them, and a zero-value
// iterator does not panic on Close.
func TestR105integIteratorStillDelivers(t *testing.T) {
	ch := make(chan types.StepResult, 2)
	ch <- types.StepResult{Text: "a"}
	ch <- types.StepResult{Text: "b"}
	close(ch)
	it := NewStreamTextIteratorFromChannel(ch)
	for _, want := range []string{"a", "b"} {
		step, err := it.Next(context.Background())
		if err != nil || step.Text != want {
			t.Fatalf("Next = %v, %v; want %q", step, err, want)
		}
	}
	if _, err := it.Next(nil); !errors.Is(err, io.EOF) { //nolint:staticcheck // nil ctx is accepted by Next
		t.Fatalf("Next at end = %v, want io.EOF", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewStreamTextIteratorFromChannel(make(chan types.StepResult)).Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next with cancelled ctx = %v, want context.Canceled", err)
	}
	var zero StreamTextIterator
	if err := zero.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := zero.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("zero-value Next after Close = %v, want io.EOF", err)
	}
}
