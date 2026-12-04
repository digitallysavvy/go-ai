package opencode

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// r117harnessSeqs: every sequence over the alphabet up to length max, REPEATS
// ALLOWED (r116fsmSeqs drops a repeated event, which is why its real-session
// run stopped at length 3 to 4).
func r117harnessSeqs(alphabet []string, max int) [][]string {
	out := [][]string{{}}
	var rec func(prefix []string)
	rec = func(prefix []string) {
		if len(prefix) == max {
			return
		}
		for _, a := range alphabet {
			cur := append(append([]string(nil), prefix...), a)
			out = append(out, cur)
			rec(cur)
		}
	}
	rec(nil)
	return out
}

func r117harnessN(def int) int {
	if v, err := strconv.Atoi(os.Getenv("R117_FSM_N")); err == nil {
		return v
	}
	if testing.Short() {
		return def - 2
	}
	return def
}

// TestR117harnessFsmRealSessionEverySequence drives a REAL session (the r116
// rig: a channel over a pipe, the real listeners, the real abort goroutine)
// through every event sequence with repeats, up to length 6 from a started turn
// and 4 from a turn whose start path is pending (R117_FSM_N overrides both
// bounds; R117_FSM_N=6 is the exhaustive run, about 15 minutes), against the
// interpreter of the transition table: after each step the session's state,
// abort count, settled / finished flags, active flag and forwarded parts equal
// the model's (converge), then the bridge says the rest. Every sequence ends in
// done, with the session inactive, at most one finish part delivered (exactly
// one when nothing cancelled, failed or closed the turn first) and a following
// prompt that proceeds (or fails at once on a closed channel) without a stuck
// drain.
func TestR117harnessFsmRealSessionEverySequence(t *testing.T) {
	type point struct {
		name     string
		initial  tstate
		alphabet []string
		max      int
	}
	points := []point{
		{"started", tsLive, []string{"cancel", "finish", "error", "exit"}, r117harnessN(6)},
		{"pending", tsWired, []string{"start", "startFail", "cancel", "finish", "error", "exit"}, r117harnessN(4)},
	}
	total := 0
	for _, p := range points {
		for _, steps := range r117harnessSeqs(p.alphabet, p.max) {
			name := p.name + "/" + strings.Join(steps, ",")
			total++
			g := r116fsmNew(t, p.initial, "")
			for _, st := range steps {
				g.step(st, false)
			}
			g.finishAndCheck(name)
			finishes := 0
			for _, e := range g.emitted() {
				if e == "finish" {
					finishes++
				}
			}
			if finishes > 1 {
				t.Fatalf("%s: %d finish parts delivered", name, finishes)
			}
			// exactly one finish when nothing cancelled, failed, closed or errored
			// the turn first: the suffix's finish is then the turn's own.
			clean := true
			for _, st := range steps {
				if st == "cancel" || st == "exit" || st == "startFail" || st == "error" {
					clean = false
				}
			}
			if clean && finishes != 1 {
				t.Fatalf("%s: %d finish parts delivered, want exactly 1", name, finishes)
			}
		}
	}
	t.Logf("r117harness fsm: %d sequences on a real session", total)
}
