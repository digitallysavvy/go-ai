package deepagents

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// The channel pins a frame's listeners when it reads the frame. A finish read
// while the turn is live is therefore delivered to the turn's own finish
// listener even when the abort settles the turn (and records the owed
// terminal) before that delivery runs. That finish IS the cancelled turn's
// terminal: it must pay the debt, or the next prompt waits the whole grace for
// a frame that has already been consumed (bridgetest lifecycle cell
// "abort-races-finish", 3 s watchdog against the 10 s grace).
func TestAbortRacingTheTurnsOwnFinishOwesNothing(t *testing.T) {
	h := newTFHarness(t)

	// Pinned before the turn's listeners: holds the finish after the reader
	// pinned it and before the turn's finish listener runs.
	entered, release := make(chan struct{}), make(chan struct{})
	var hold sync.Once
	unsubHold := h.ch.On(harness.PartTypeFinish, func(bridge.Event) {
		hold.Do(func() { close(entered); <-release })
	})
	defer unsubHold()

	ctx, cancel := context.WithCancelCause(context.Background())
	first, started := h.startAsync(ctx, "Count.")
	h.awaitStart(started, "the first turn")

	// Pinned after the turn's listeners: reports that the delivery of the
	// finish to the turn has run.
	delivered := make(chan struct{})
	var after sync.Once
	unsubAfter := h.ch.On(harness.PartTypeFinish, func(bridge.Event) {
		after.Do(func() { close(delivered) })
	})
	defer unsubAfter()

	h.frame("finish")
	tfWait(t, entered, "the finish reaching its listeners")

	cause := errors.New("cancelled")
	cancel(cause)
	tfWait(t, first.control.Done(), "the aborted turn")
	if !errors.Is(first.control.Err(), cause) {
		t.Fatalf("aborted turn error = %v, want the cancel cause", first.control.Err())
	}
	if !h.ch.TurnDrain().Pending() {
		t.Fatal("precondition: the abort of a started turn records an owed terminal")
	}

	close(release)
	tfWait(t, delivered, "the finish delivery")

	if h.ch.TurnDrain().Pending() {
		t.Fatal("the cancelled turn's own finish was consumed but its terminal is still owed: the next prompt would wait the whole grace")
	}

	second, started2 := h.startAsync(context.Background(), "Next.")
	h.awaitStart(started2, "the next turn")
	h.read(h.frame("text-delta"))
	h.read(h.frame("finish"))
	tfWait(t, second.control.Done(), "the next turn")
	if err := second.control.Err(); err != nil {
		t.Fatalf("next turn error = %v", err)
	}
}
