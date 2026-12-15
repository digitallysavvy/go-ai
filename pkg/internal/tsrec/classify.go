package tsrec

import (
	"fmt"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// Families a complete record falls in.
const (
	FamilyWire          = "a-wire"           // model calls with HTTP exchanges: WireSuite replay
	FamilyPure          = "b-pure"           // literal call in, literal out: recorded unit-function calls
	FamilyPureCandidate = "b-hook-needed"    // no model call, no HTTP, no recorded unit call: needs the function hook
	FamilyOther         = "c-not-mechanical" // anything else
)

// SupportedMatchers are the matchers the Go runner evaluates (match.go). A
// record that uses another one is partial, and the runner fails a case that
// carries one (never skips it).
var SupportedMatchers = map[string]bool{
	"toBe": true, "toEqual": true, "toStrictEqual": true, "toBeUndefined": true, "toBeDefined": true,
	"toBeNull": true, "toBeTruthy": true, "toBeFalsy": true, "toContain": true, "toContainEqual": true,
	"toHaveLength": true, "toMatchObject": true, "toBeGreaterThan": true, "toBeGreaterThanOrEqual": true,
	"toBeLessThan": true, "toBeLessThanOrEqual": true, "toMatch": true, "toHaveProperty": true,
	"toThrow": true, "toThrowError": true, "toBeNaN": true, "toBeCloseTo": true,
	"toMatchInlineSnapshot": true, "toMatchSnapshot": true, "toBeTypeOf": true, "toBeInstanceOf": true,
}

// Reasons returns why a record is partial (nil: complete). c is the case the
// record joined to; recs is the number of records of that case.
func Reasons(j Joined, recsOfKey int) []string {
	w := j.W
	set := map[string]bool{}
	add := func(r string) { set[r] = true }
	if j.Status != "passed" {
		add("ts-test-" + j.Status)
	}
	if len(w.Assertions) == 0 {
		add("no-assertions")
	}
	if w.AssertionCalls != len(w.Assertions) {
		add(fmt.Sprintf("uncaptured-assertions:%d-of-%d", len(w.Assertions), w.AssertionCalls))
	}
	if j.Ambiguous {
		add("each-title-ambiguous")
	}
	if strings.Contains(j.CaseFlags, "dynamic") {
		add("dynamic-title")
	}
	if _, _, ok := titleRegexp(stripOccSuffix(j.Name)); ok {
		if j.CaseEach == 0 {
			add("each-table-unknown")
		} else if recsOfKey != j.CaseEach {
			add(fmt.Sprintf("each-count-mismatch:%d-of-%d", recsOfKey, j.CaseEach))
		}
	}
	for _, a := range w.Assertions {
		if !SupportedMatchers[a.Matcher] {
			add("unsupported-matcher:" + a.Matcher)
		}
		if a.Spy {
			add("spy-matcher")
		}
		if a.Failed {
			add("assertion-failed-in-passing-test")
		}
		if a.Snapshot != nil && a.Snapshot.Missing {
			add("snapshot-missing")
		}
		for _, f := range a.Flags {
			switch {
			case f == "function":
				add("callback-or-function-value")
			case f == "spy":
				add("spy-value")
			case f == "stream" || f == "blob" || f == "circular" || f == "symbol" || f == "truncated" || f == "poll":
				add("non-serialisable:" + f)
			case strings.HasPrefix(f, "class-instance:"):
				if a.Matcher == "toStrictEqual" || a.Matcher == "toBeInstanceOf" {
					add("class-instance")
				}
			}
		}
	}
	for _, c := range w.Calls {
		for _, f := range c.ArgsFlags {
			switch f {
			case "function":
				add("callback-input")
			case "spy":
				add("spy-input")
			case "stream":
				add("stream-input")
			case "truncated":
				add("non-serialisable:truncated")
			}
		}
	}
	// Only the unit calls an assertion follows matter, and only when the
	// test replays through them (a wire test's helper calls are not inputs).
	if Family(w) == FamilyPure {
		used := map[int]bool{}
		for _, a := range w.Assertions {
			used[a.LastCall] = true
		}
		for i, c := range w.FnCalls {
			if !used[i] {
				continue
			}
			for _, f := range c.ArgsFlags {
				switch f {
				case "function":
					add("callback-input")
				case "spy":
					add("spy-input")
				case "stream":
					add("stream-input")
				case "truncated":
					add("non-serialisable:truncated")
				}
			}
		}
	}
	for _, h := range w.HTTP {
		if h.Response == nil {
			add("http-response-missing")
		} else if h.Response.Type == "controlled-stream" {
			add("controlled-stream")
		}
	}
	for n := range w.Vi {
		if r := viReason(n); r != "" {
			add(r)
		}
	}
	for _, n := range w.FileVi {
		if r := viReason(n); r != "" {
			add(r)
		}
	}
	var out []string
	for r := range set {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

func viReason(n string) string {
	switch n {
	case "useFakeTimers", "setSystemTime", "advanceTimersByTime", "advanceTimersByTimeAsync", "advanceTimersToNextTimer",
		"runAllTimers", "runAllTimersAsync", "runOnlyPendingTimers", "runOnlyPendingTimersAsync":
		return "timer-use"
	case "spyOn", "stubGlobal", "stubEnv":
		return "global-spy"
	case "fn":
		return "mock-function"
	case "mock":
		return "module-mock"
	case "waitFor", "waitUntil":
		return "async-polling"
	}
	return ""
}

// Family classifies a record by what the Go side has to replay.
func Family(w tsfixture.WireTest) string {
	if len(w.Calls) > 0 {
		allThrow := true
		for _, c := range w.Calls {
			if c.Error == nil {
				allThrow = false
			}
		}
		if len(w.HTTP) > 0 || allThrow {
			return FamilyWire
		}
		return FamilyOther
	}
	if len(w.HTTP) > 0 {
		return FamilyOther
	}
	if len(w.FnCalls) > 0 {
		return FamilyPure
	}
	if len(w.Assertions) > 0 {
		return FamilyPureCandidate
	}
	return FamilyOther
}

func stripOccSuffix(s string) string {
	if i := strings.LastIndex(s, " #"); i > 0 {
		allDigits := i+2 < len(s)
		for _, r := range s[i+2:] {
			if r < '0' || r > '9' {
				allDigits = false
			}
		}
		if allDigits {
			return s[:i]
		}
	}
	return s
}
