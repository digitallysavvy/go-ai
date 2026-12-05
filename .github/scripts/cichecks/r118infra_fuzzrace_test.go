package main

import (
	"fmt"
	"strings"
	"testing"
)

// Round 118: the coordinator-deadline rerun must never forgive a real failure.
// Generated: the exact race shape with one real-failure fragment inserted at
// every line position, with every indentation, LF and CRLF; each must NOT be
// classified as the race. And benign variations of the race shape still are.

var r118fuzzRaceLines = []string{
	"fuzz: elapsed: 11s, execs: 58599 (4408/sec), new interesting: 106 (total: 191)",
	"--- FAIL: FuzzHasCycle (11.02s)",
	"    context deadline exceeded",
	"FAIL",
	"exit status 1",
	"FAIL\tgithub.com/digitallysavvy/go-ai/pkg/internal/cycleguard\t11.037s",
}

var r118fuzzRealFailures = []string{
	"panic: boom",
	"panic: runtime error: index out of range [3] with length 3",
	"fatal error: concurrent map writes",
	"fatal error: all goroutines are asleep - deadlock!",
	"goroutine 7 [running]:",
	"runtime: out of memory: cannot allocate 8589934592-byte block",
	"signal: killed",
	"SIGSEGV: segmentation violation",
	"fuzzing process hung or terminated unexpectedly: exit status 2",
	"fuzzing process hung or terminated unexpectedly: signal: killed",
	"fuzz: minimizing 12-byte failing input file",
	"Failing input written to testdata/fuzz/FuzzHasCycle/0123abcd",
	"To re-run:\ngo test -run=FuzzHasCycle/0123abcd",
	"fuzz_test.go:30: HasCycle and Check disagree",
	"WARNING: DATA RACE",
	"--- FAIL: FuzzHasCycle/seed#0 (0.00s)",
	"--- FAIL: FuzzOther (0.10s)",
	"    --- FAIL: FuzzHasCycle (0.00s)",
	"failure while testing seed corpus entry: FuzzHasCycle/seed#0",
	"exit status 2",
	"testing: warning: no tests to run",
	"unexpected end of JSON input",
	"    panic: boom [recovered]",
	"--- FAIL: FuzzHasCycle (11.02s)\n    context deadline exceeded",
}

func TestR118infraFuzzDeadlineRaceNeverForgivesARealFailure(t *testing.T) {
	cells := 0
	for _, frag := range r118fuzzRealFailures {
		for pos := 0; pos <= len(r118fuzzRaceLines); pos++ {
			for _, indent := range []string{"", "    ", "\t"} {
				lines := append([]string{}, r118fuzzRaceLines[:pos]...)
				for _, fl := range strings.Split(frag, "\n") {
					lines = append(lines, indent+fl)
				}
				lines = append(lines, r118fuzzRaceLines[pos:]...)
				for _, nl := range []string{"\n", "\r\n"} {
					out := strings.Join(lines, nl) + nl
					cells++
					if IsFuzzDeadlineRace(out, "FuzzHasCycle") {
						t.Errorf("a real failure was forgiven as the coordinator race (fragment %q at line %d, indent %q, %q):\n%s", frag, pos, indent, nl, out)
					}
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}

func TestR118infraFuzzDeadlineRaceBenignVariationsStillRecognised(t *testing.T) {
	base := strings.Join(r118fuzzRaceLines, "\n") + "\n"
	if !IsFuzzDeadlineRace(base, "FuzzHasCycle") {
		t.Fatal("the exact shape is not recognised")
	}
	// more progress lines, a coverage warning, blank lines, the missing trailing newline
	for i, out := range []string{
		"warning: the test binary was not built with coverage instrumentation, so fuzzing will run without coverage guidance and may be slow; use -race to enable\n" + base,
		"fuzz: gathering baseline coverage: 0/2 completed\nfuzz: gathering baseline coverage: 2/2 completed, now fuzzing with 4 workers\n" + base,
		"fuzz: elapsed: 3s, execs: 1 (0/sec), new interesting: 0 (total: 5)\n" + base,
		"\n" + base + "\n",
		strings.TrimSuffix(base, "\n"),
		"go: downloading golang.org/x/net v0.1.0\n" + base,
	} {
		if !IsFuzzDeadlineRace(out, "FuzzHasCycle") {
			t.Errorf("variation %d is not recognised:\n%s", i, out)
		}
	}
	_ = fmt.Sprint
}
