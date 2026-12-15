package tsrec

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// Result states of a key.
const (
	StateProved  = "proved"
	StateFailed  = "failed"
	StatePartial = "partial"
)

// Result is the outcome for one case key (all its records).
type Result struct {
	Key     string
	State   string
	Fixture string
	Test    string
	Note    string
}

// PureFn is the Go side of one recorded unit function: decoded arguments in,
// the value (or error) out. An adapter does only the type conversion of the
// arguments; it never looks at the expected values.
type PureFn func(args []interface{}) (interface{}, error)

type recVerdict struct {
	state string // proved, failed, partial
	notes []string
}

func (v *recVerdict) fail(f string, a ...interface{}) {
	v.state = StateFailed
	v.notes = append(v.notes, fmt.Sprintf(f, a...))
}

func (v *recVerdict) partial(f string, a ...interface{}) {
	if v.state != StateFailed {
		v.state = StatePartial
	}
	v.notes = append(v.notes, fmt.Sprintf(f, a...))
}

// ReplayPure replays the complete records of a pure-function recording: each
// assertion is linked to the unit call whose result it received (the TS
// received value must equal that call's recorded result, or the call's
// recorded error for a throw), the Go function runs on the recorded
// arguments, and the assertion is checked on the Go outcome. A record that is
// not complete, an assertion that cannot be linked, or a function with no
// adapter is never counted as proved. A failed assertion, an unknown function
// and an unsupported matcher fail the test.
func ReplayPure(t *testing.T, fixture string, recs []tsfixture.WireTest, adapters map[string]PureFn) []Result {
	t.Helper()
	byKey := map[string]*recVerdict{}
	var order []string
	for _, w := range recs {
		w := w
		v := byKey[w.Key]
		if v == nil {
			v = &recVerdict{state: StateProved}
			byKey[w.Key] = v
			order = append(order, w.Key)
		}
		t.Run(shortKey(w.Key)+"/"+truncate(w.Test, 90), func(t *testing.T) {
			rv, errs := replayPureRecord(w, adapters)
			for _, e := range errs {
				t.Error(e)
			}
			merge(v, rv, w.Test)
		})
	}
	return results(order, byKey, fixture, t.Name())
}

// PureResults is ReplayPure without a test: the per-key results and the
// failure messages (what ReplayPure reports through t.Error).
func PureResults(fixture string, recs []tsfixture.WireTest, adapters map[string]PureFn) ([]Result, []string) {
	byKey := map[string]*recVerdict{}
	var order, all []string
	for _, w := range recs {
		v := byKey[w.Key]
		if v == nil {
			v = &recVerdict{state: StateProved}
			byKey[w.Key] = v
			order = append(order, w.Key)
		}
		rv, errs := replayPureRecord(w, adapters)
		all = append(all, errs...)
		merge(v, rv, w.Test)
	}
	return results(order, byKey, fixture, ""), all
}

func replayPureRecord(w tsfixture.WireTest, adapters map[string]PureFn) (*recVerdict, []string) {
	var errs []string
	v := &recVerdict{state: StateProved}
	if !w.Complete {
		v.partial("record is partial: %s", strings.Join(w.Partial, ","))
		return v, nil
	}
	if len(w.Assertions) == 0 {
		v.partial("no assertions")
		return v, nil
	}
	type outcome struct {
		val  interface{}
		err  error
		done bool
	}
	outs := map[int]*outcome{}
	for _, a := range w.Assertions {
		ci := a.LastCall
		if ci < 0 || ci >= len(w.FnCalls) {
			v.partial("assertion %d (%s) follows no recorded unit call", a.I, a.Matcher)
			continue
		}
		fc := w.FnCalls[ci]
		isThrow := strings.HasPrefix(a.Matcher, "toThrow") || hasMod(a.Mods, "rejects")
		// The received value must be what the unit call returned (or threw).
		if isThrow {
			if fc.Error == nil {
				v.partial("assertion %d (%s): the recorded call %s did not throw", a.I, a.Matcher, fc.Fn)
				continue
			}
		} else {
			want := Decode(a.Received)
			have := Decode(fc.Result)
			if fc.Error != nil {
				v.partial("assertion %d (%s): the call threw", a.I, a.Matcher)
				continue
			}
			if eq, err := equals(want, have, eqMode{}); err != nil || !eq {
				v.partial("assertion %d (%s) is on a value derived from %s's result (src %q)", a.I, a.Matcher, fc.Fn, a.Src)
				continue
			}
		}
		fn := adapters[fc.Fn]
		if fn == nil {
			v.fail("assertion %d: unknown operation %s (no adapter)", a.I, fc.Fn)
			errs = append(errs, fmt.Sprintf("%s: unknown operation %s", w.Key, fc.Fn))
			continue
		}
		o := outs[ci]
		if o == nil {
			args, _ := Decode(fc.Args).([]interface{})
			val, err := fn(args)
			o = &outcome{val: val, err: err, done: true}
			outs[ci] = o
		}
		err := Check(a, Got{Value: o.val, Err: o.err})
		if err != nil {
			v.fail("assertion %d (%s, line %d): %v", a.I, a.Matcher, a.Line, err)
			errs = append(errs, fmt.Sprintf("%s: assertion %d (%s, TS line %d, src %q): %v", w.Key, a.I, a.Matcher, a.Line, a.Src, err))
		}
	}
	return v, errs
}

// PureLinked reports whether every assertion of a pure-function record is on
// the result (or error) of the unit call it follows, which is what the
// replay needs to check it; otherwise why not.
func PureLinked(w tsfixture.WireTest) (bool, string) {
	if len(w.Assertions) == 0 {
		return false, "no assertions"
	}
	for _, a := range w.Assertions {
		ci := a.LastCall
		if ci < 0 || ci >= len(w.FnCalls) {
			return false, "assertion follows no unit call"
		}
		fc := w.FnCalls[ci]
		if strings.HasPrefix(a.Matcher, "toThrow") || hasMod(a.Mods, "rejects") {
			if fc.Error == nil {
				return false, "throw assertion on a call that did not throw"
			}
			continue
		}
		if fc.Error != nil {
			return false, "assertion after a call that threw"
		}
		if eq, err := equals(Decode(a.Received), Decode(fc.Result), eqMode{}); err != nil || !eq {
			return false, "assertion on a value derived from the result"
		}
	}
	return true, ""
}

func hasMod(mods []string, m string) bool {
	for _, x := range mods {
		if x == m {
			return true
		}
	}
	return false
}

func merge(dst, src *recVerdict, test string) {
	switch {
	case src.state == StateFailed:
		dst.state = StateFailed
	case src.state == StatePartial && dst.state != StateFailed:
		dst.state = StatePartial
	}
	for _, n := range src.notes {
		dst.notes = append(dst.notes, truncate(test, 60)+": "+n)
	}
}

func results(order []string, byKey map[string]*recVerdict, fixture, test string) []Result {
	var out []Result
	for _, k := range order {
		v := byKey[k]
		note := strings.Join(v.notes, " | ")
		if len(note) > 400 {
			note = note[:400] + "..."
		}
		out = append(out, Result{Key: k, State: v.state, Fixture: fixture, Test: test, Note: note})
	}
	return out
}

func shortKey(k string) string {
	if len(k) > 12 {
		return k[:12]
	}
	return k
}

func truncate(s string, n int) string {
	s = strings.NewReplacer("\n", " ", "\t", " ").Replace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

var evidenceMu sync.Mutex

// WriteEvidence appends the results to the file named by TSREC_EVIDENCE, one
// line per key: key, state, fixture file, runner test, note. Nothing is
// written when the variable is unset.
func WriteEvidence(rs []Result) {
	path := os.Getenv("TSREC_EVIDENCE")
	if path == "" {
		return
	}
	evidenceMu.Lock()
	defer evidenceMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close() //nolint:errcheck
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Key < rs[j].Key })
	for _, r := range rs {
		fmt.Fprintf(f, "%s\t%s\t%s\t%s\t%s\n", r.Key, r.State, r.Fixture, r.Test, strings.NewReplacer("\t", " ", "\n", " ").Replace(r.Note))
	}
}

// Counts summarises results for a test log.
func Counts(rs []Result) (proved, failed, partial int) {
	for _, r := range rs {
		switch r.State {
		case StateProved:
			proved++
		case StateFailed:
			failed++
		default:
			partial++
		}
	}
	return
}
