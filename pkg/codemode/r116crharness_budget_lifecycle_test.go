package codemode

import (
	"fmt"
	"testing"
	"time"
)

// cpuBudget exit-event table (round 116 crharness): every sequence of up to
// four events after start, compared with a small model. The meter is a fake
// clock the test advances and the limit is one hour, so the real timer never
// fires and no wall-clock time is asserted; fire is called by hand.
func TestR116crharnessCPUBudgetEvents(t *testing.T) {
	const limit = time.Hour
	events := []string{"pause", "resume", "stop", "tick", "fire"}
	var run func(seq []string)
	run = func(seq []string) {
		if len(seq) == 4 {
			return
		}
		for _, e := range events {
			next := append(append([]string(nil), seq...), e)
			check(t, limit, next)
			run(next)
		}
	}
	run(nil)
}

func check(t *testing.T, limit time.Duration, seq []string) {
	t.Helper()
	var now time.Duration
	b := &cpuBudget{limit: limit, meter: func() time.Duration { return now }}
	calls := 0
	b.start(func() { calls++ })
	defer b.stop()

	// model
	running, stopped, expired := true, false, false
	var used, since time.Duration
	for _, e := range seq {
		switch e {
		case "pause":
			b.pause()
			if running && !stopped {
				used += now - since
				running = false
			}
		case "resume":
			b.resume()
			if !running && !stopped && !expired {
				running = true
				since = now
			}
		case "stop":
			b.stop()
			stopped = true
		case "tick":
			now += 25 * time.Minute
		case "fire":
			b.fire()
			if !stopped && !expired && running && limit-(used+now-since) <= 0 {
				expired = true
			}
		}
	}
	name := fmt.Sprint(seq)
	if got := b.hasExpired(); got != expired {
		t.Errorf("%s: hasExpired = %v, model %v", name, got, expired)
	}
	wantCalls := 0
	if expired {
		wantCalls = 1
	}
	if calls != wantCalls {
		t.Errorf("%s: onExpire ran %d times, want %d", name, calls, wantCalls)
	}
	if stopped && !expired && b.hasExpired() {
		t.Errorf("%s: a stopped budget expired", name)
	}
}
