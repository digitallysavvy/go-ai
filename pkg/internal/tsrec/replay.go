package tsrec

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Result states of a key.
const (
	StateProved  = "proved"
	StateFailed  = "failed"
	StatePartial = "partial"
	// StateNoGoUnit: the TS unit has no Go counterpart.
	StateNoGoUnit = "no-go-unit"
	// StateNeedsHook: the Go unit exists in another area's package and is
	// not reachable through exported entry points.
	StateNeedsHook = "needs-area-hook"
)

// Failure is one failed assertion of a case: what the TS test expected and
// what Go produced (both normalised to one line).
type Failure struct {
	Expected string
	Actual   string
}

// Result is the outcome for one case key (all its records).
type Result struct {
	Key     string
	State   string
	Fixture string
	Test    string
	Note    string
	// Failures is set when State is failed.
	Failures []Failure
}

// PureFn is the Go side of one recorded unit function: decoded arguments in,
// the value (or error) out. An adapter does only the type conversion of the
// arguments; it never looks at the expected values.
type PureFn func(args []interface{}) (interface{}, error)

type recVerdict struct {
	state    string // proved, failed, partial, no-go-unit, needs-area-hook
	notes    []string
	failures []Failure
}

// failAssert records a failed assertion with the expected value as the TS
// test wrote it and the Go outcome.
func (v *recVerdict) failAssert(a tsfixture.RecAssertion, loc string, err error) {
	exp := make([]interface{}, len(a.Expected))
	for i, e := range a.Expected {
		exp[i] = Decode(e)
	}
	mods := strings.Join(a.Mods, ".")
	if mods != "" {
		mods += "."
	}
	expText := fmt.Sprint(exp)
	if b, jerr := jsonstr.StdMarshal(jsonable(exp)); jerr == nil {
		expText = string(b)
	}
	v.fail("assertion %d (%s, line %d): %v", a.I, a.Matcher, a.Line, err)
	v.failures = append(v.failures, Failure{
		Expected: oneLine(fmt.Sprintf("%s%s %s", mods, a.Matcher, expText)),
		Actual:   oneLine(fmt.Sprintf("%s%v", loc, err)),
	})
}

func oneLine(s string) string {
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	if len(s) > 3000 {
		s = s[:3000] + "..."
	}
	return s
}

func (v *recVerdict) fail(f string, a ...interface{}) {
	v.state = StateFailed
	v.notes = append(v.notes, cycleguard.Sprintf(f, a...))
}

func (v *recVerdict) partial(f string, a ...interface{}) {
	if v.state != StateFailed {
		v.state = StatePartial
	}
	v.notes = append(v.notes, cycleguard.Sprintf(f, a...))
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
	return ReplayPureSpec(t, fixture, recs, PureSpec{Adapters: adapters})
}

// PureSpec is the adapter table of one TS test file: the Go side of each
// recorded unit function, plus the units that have no Go side (reason per
// unit name). Assertion failures are not t.Errors here: they are returned in
// the results and judged by CheckKnown against known_failures.tsv.
type PureSpec struct {
	Adapters map[string]PureFn
	// Raw adapters get the arguments as recorded JSON text as well (for a
	// unit whose result depends on object key order, which decoded maps lose).
	// A unit is listed in Adapters or Raw, not both.
	Raw       map[string]PureFnRaw
	NoGo      map[string]string
	NeedsHook map[string]string
}

// Untranslatable is returned by an adapter for a recorded call whose
// arguments it cannot represent in Go (a zod schema, a callback, a JS-only
// object). The record is partial with that reason; it is never a failure.
type Untranslatable struct{ Why string }

func (u *Untranslatable) Error() string { return "untranslatable: " + u.Why }

// PureFnRaw is a PureFn that also gets the recorded argument list as JSON.
type PureFnRaw func(args []interface{}, raw json.RawMessage) (interface{}, error)

// ReplayPureSpec is ReplayPure with the full adapter table.
func ReplayPureSpec(t *testing.T, fixture string, recs []tsfixture.WireTest, spec PureSpec) []Result {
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
			rv, errs := replayPureRecord(w, spec)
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
		rv, errs := replayPureRecord(w, PureSpec{Adapters: adapters})
		all = append(all, errs...)
		merge(v, rv, w.Test)
	}
	return results(order, byKey, fixture, ""), all
}

func replayPureRecord(w tsfixture.WireTest, spec PureSpec) (*recVerdict, []string) {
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
		if why, ok := spec.NoGo[fc.Fn]; ok {
			if v.state == StateProved {
				v.state = StateNoGoUnit
			}
			v.notes = append(v.notes, fc.Fn+": "+why)
			continue
		}
		if why, ok := spec.NeedsHook[fc.Fn]; ok {
			if v.state == StateProved {
				v.state = StateNeedsHook
			}
			v.notes = append(v.notes, fc.Fn+": "+why)
			continue
		}
		isThrow := strings.HasPrefix(a.Matcher, "toThrow") || hasMod(a.Mods, "rejects")
		var path []pathSeg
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
				segs, ok := derivedPath(a.Src, have, want)
				if !ok {
					v.partial("assertion %d (%s) is on a value derived from %s's result (src %q)", a.I, a.Matcher, fc.Fn, a.Src)
					continue
				}
				path = segs
			}
		}
		if hasMod(fc.ArgsFlags, "circular") {
			v.partial("assertion %d (%s): %s: the arguments hold a circular structure the recording could not keep", a.I, a.Matcher, fc.Fn)
			continue
		}
		fn := spec.Adapters[fc.Fn]
		if rf := spec.Raw[fc.Fn]; rf != nil {
			raw := fc.ArgsRaw
			fn = func(args []interface{}) (interface{}, error) { return rf(args, raw) }
		}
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
		var ut *Untranslatable
		if errors.As(o.err, &ut) {
			v.partial("assertion %d (%s): %s: %s", a.I, a.Matcher, fc.Fn, ut.Why)
			continue
		}
		gv := o.val
		loc := ""
		if path != nil && o.err == nil {
			d, ok := evalPath(FromGo(o.val), path)
			if !ok {
				v.failAssert(a, "", fmt.Errorf("the Go result has no value at path %s (a property of a missing value)", pathText(path)))
				continue
			}
			gv = d
			loc = "at " + pathText(path) + ": "
		}
		err := Check(a, Got{Value: gv, Err: o.err})
		if err != nil && IsUnsupported(err) && strings.Contains(err.Error(), "object identity") {
			// toBe on an object: identity is not in a recording, so the
			// assertion cannot be judged (partial, never a failure).
			v.partial("assertion %d (%s): %v", a.I, a.Matcher, err)
			continue
		}
		if err != nil {
			dumpFailure(w.Key, a, gv)
			v.failAssert(a, loc, err)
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
	if dst.state == StateNoGoUnit || dst.state == StateNeedsHook {
		if src.state == StatePartial {
			dst.state = StatePartial
		}
	}
	dst.failures = append(dst.failures, src.failures...)
	switch src.state {
	case StateNoGoUnit, StateNeedsHook:
		if dst.state == StateProved {
			dst.state = src.state
		}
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
		out = append(out, Result{Key: k, State: v.state, Fixture: fixture, Test: test, Note: note, Failures: v.failures})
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
		_, _ = fmt.Fprintf(f, "%s\t%s\t%s\t%s\t%s\n", r.Key, r.State, r.Fixture, r.Test, strings.NewReplacer("\t", " ", "\n", " ").Replace(r.Note))
	}
}

// AllCounts counts results per state.
func AllCounts(rs []Result) map[string]int {
	m := map[string]int{}
	for _, r := range rs {
		m[r.State]++
	}
	return m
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

// dumpFailure writes the Go value and the recorded expected value of a failed
// assertion to the directory named by TSREC_DUMP (debugging aid, off by
// default): <key>.got.json and <key>.want.json.
func dumpFailure(key string, a tsfixture.RecAssertion, got interface{}) {
	dir := os.Getenv("TSREC_DUMP")
	if dir == "" {
		return
	}
	g, _ := jsonstr.StdMarshalIndent(jsonable(FromGo(got)), "", " ")
	exp := make([]interface{}, len(a.Expected))
	for i, e := range a.Expected {
		exp[i] = Decode(e)
	}
	e, _ := jsonstr.StdMarshalIndent(jsonable(exp), "", " ")
	_ = os.WriteFile(dir+"/"+key+".got.json", g, 0o644)
	_ = os.WriteFile(dir+"/"+key+".want.json", e, 0o644)
}

// jsonable converts a decoded recorder value back to plain JSON values:
// Undefined becomes a missing property (or null in a list).
func jsonable(v interface{}) interface{} {
	switch x := v.(type) {
	case Undefined:
		return nil
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = jsonable(e)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			if _, u := e.(Undefined); u {
				continue
			}
			out[k] = jsonable(e)
		}
		return out
	}
	return v
}
