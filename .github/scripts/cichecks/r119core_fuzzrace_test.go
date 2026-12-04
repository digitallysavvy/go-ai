package main

import (
	"math/rand"
	"strings"
	"testing"
)

// Round 119: IsFuzzDeadlineRace against an independent oracle over all line
// sequences up to length 4 of a pool of benign, race and real-failure lines
// (exhaustive) plus 200000 random sequences of length 5 to 9. The oracle: the
// output is the race iff exactly one line is the target's FAIL line, the very
// next line is "context deadline exceeded", no other line is that text, and
// every other line is from the benign pool.
func TestR119coreFuzzDeadlineRaceOracle(t *testing.T) {
	const target = "FuzzHasCycle"
	failLine := "--- FAIL: " + target + " (11.02s)"
	deadline := "    context deadline exceeded"
	benign := []string{
		"", "FAIL", "exit status 1",
		"fuzz: elapsed: 11s, execs: 58599 (4408/sec), new interesting: 106 (total: 191)",
		"fuzz: elapsed: 0s, gathering baseline coverage: 0/10 completed",
		"warning: starting with empty corpus",
		"go: downloading example.com/x v1.0.0",
		"FAIL\tgithub.com/digitallysavvy/go-ai/pkg/internal/cycleguard\t11.037s",
	}
	real := []string{
		"panic: boom", "fatal error: concurrent map writes", "goroutine 7 [running]:", "signal: killed",
		"fuzzing process hung or terminated unexpectedly: exit status 2", "fuzz: minimizing 12-byte failing input file",
		"Failing input written to testdata/fuzz/FuzzHasCycle/0123abcd", "fuzz_test.go:30: disagree", "WARNING: DATA RACE",
		"--- FAIL: FuzzOther (0.10s)", "--- FAIL: FuzzHasCycleX (0.10s)", "--- FAIL: FuzzHasCycle/seed#0 (0.00s)",
		"exit status 2", "FAIL\tgithub.com/x/y [build failed]", "FAIL\tgithub.com/x/y\t0.5s extra", "fuzz: elapsed: 3s, execs: 1 (1/sec) crashers: 1",
		"ok  \tgithub.com/x/y\t0.5s", "testing: warning: no tests to run", "    panic: boom [recovered]", "# github.com/x/y",
	}
	pool := append(append(append([]string{}, benign...), real...), failLine, deadline)
	benignSet := map[string]bool{}
	for _, b := range benign {
		benignSet[strings.TrimSpace(b)] = true
	}
	oracle := func(lines []string) bool {
		fails := 0
		for i, l := range lines {
			tl := strings.TrimSpace(l)
			switch {
			case tl == strings.TrimSpace(failLine):
				fails++
				if i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != "context deadline exceeded" {
					return false
				}
			case tl == "context deadline exceeded":
				if i == 0 || strings.TrimSpace(lines[i-1]) != strings.TrimSpace(failLine) {
					return false
				}
			case benignSet[tl]:
			default:
				return false
			}
		}
		return fails == 1
	}
	cells := 0
	check := func(lines []string) {
		for _, nl := range []string{"\n", "\r\n"} {
			out := strings.Join(lines, nl) + nl
			cells++
			if got, want := IsFuzzDeadlineRace(out, target), oracle(lines); got != want {
				t.Fatalf("IsFuzzDeadlineRace = %v, oracle %v for %q", got, want, lines)
			}
		}
	}
	var rec func(prefix []string, n int)
	rec = func(prefix []string, n int) {
		if len(prefix) > 0 {
			check(prefix)
		}
		if len(prefix) == n {
			return
		}
		for _, l := range pool {
			rec(append(prefix, l), n)
		}
	}
	rec(nil, 3)
	rng := rand.New(rand.NewSource(119))
	for i := 0; i < 200000; i++ {
		n := 4 + rng.Intn(6)
		lines := make([]string, 0, n)
		if rng.Intn(2) == 0 { // bias towards the race shape
			lines = append(lines, failLine, deadline)
		}
		for len(lines) < n {
			lines = append(lines, pool[rng.Intn(len(pool))])
		}
		rng.Shuffle(len(lines), func(a, b int) {
			if rng.Intn(3) == 0 {
				lines[a], lines[b] = lines[b], lines[a]
			}
		})
		check(lines)
	}
	t.Logf("%d cells", cells)
}
