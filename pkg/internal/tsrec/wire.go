package tsrec

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// obs is the observable surface of one replayed test, the same shape for the
// TS recording and for the Go replay:
//
//	{"calls": [{"result": ..., "error": ..., "stream": [...]}],
//	 "http":  [{"method", "headers": {...}, "body": <json or text>}]}
type obs = map[string]interface{}

func tsObs(w tsfixture.WireTest) obs {
	var calls, https []interface{}
	for _, c := range w.Calls {
		m := map[string]interface{}{}
		if c.Result != nil {
			m["result"] = c.Result
		}
		if c.Error != nil {
			m["error"] = c.Error
		}
		if c.Parts != nil {
			m["stream"] = tsfixture.WireUnwrap(c.Parts)
		}
		calls = append(calls, m)
	}
	for _, h := range w.HTTP {
		https = append(https, map[string]interface{}{"method": h.Method, "headers": toIface(h.Headers), "body": bodyValue(h.Body())})
	}
	return obs{"calls": calls, "http": https}
}

func goObs(w tsfixture.WireTest, gots []tsfixture.WireGot, srv *tsfixture.WireServer) obs {
	var calls, https []interface{}
	for _, g := range gots {
		m := map[string]interface{}{}
		if g.Err != nil {
			m["error"] = map[string]interface{}{"$error": map[string]interface{}{"name": "Error", "message": g.Err.Error()}}
		}
		if g.Result != nil {
			r := jsonRoundTrip(g.Result).(map[string]interface{})
			if st, ok := r["stream"]; ok {
				m["stream"] = st
				delete(r, "stream")
			}
			m["result"] = r
		}
		calls = append(calls, m)
	}
	for j := range w.HTTP {
		var found map[string]interface{}
		for _, r := range srv.Got {
			if r.Matched == j {
				h := map[string]interface{}{}
				for k, v := range r.Header {
					if len(v) > 0 {
						h[strings.ToLower(k)] = v[0]
					}
				}
				found = map[string]interface{}{"method": r.Method, "headers": h, "body": bodyValue(r.Body)}
				break
			}
		}
		if found == nil {
			found = map[string]interface{}{}
		}
		https = append(https, found)
	}
	return obs{"calls": calls, "http": https}
}

func toIface(h map[string]string) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range h {
		out[strings.ToLower(k)] = v
	}
	return out
}

func bodyValue(b []byte) interface{} {
	if len(b) == 0 {
		return Undefined{}
	}
	var v interface{}
	if json.Unmarshal(b, &v) == nil {
		return v
	}
	return string(b)
}

func jsonRoundTrip(v interface{}) interface{} {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]interface{}{}
	}
	var out interface{}
	_ = json.Unmarshal(b, &out)
	return out
}

// pathStep is one segment of a path into an obs.
type pathStep struct {
	key string
	idx int // -1 for a key
}

func fmtPath(p []pathStep) string {
	var b strings.Builder
	for _, s := range p {
		if s.idx >= 0 {
			fmt.Fprintf(&b, "[%d]", s.idx)
		} else {
			b.WriteString("." + s.key)
		}
	}
	return b.String()
}

func lookup(v interface{}, p []pathStep) interface{} {
	for _, s := range p {
		switch x := v.(type) {
		case map[string]interface{}:
			n, ok := x[s.key]
			if !ok || s.idx >= 0 {
				return Undefined{}
			}
			v = n
		case []interface{}:
			if s.idx < 0 || s.idx >= len(x) {
				return Undefined{}
			}
			v = x[s.idx]
		default:
			return Undefined{}
		}
	}
	return v
}

// findPaths returns the paths in tsObs whose value equals want (strictly,
// recorder forms decoded). Containers on the path to a match are not matches
// of a smaller value, so equal values are found at every depth they occur.
func findPaths(root interface{}, want interface{}) [][]pathStep {
	var out [][]pathStep
	var walk func(v interface{}, p []pathStep)
	walk = func(v interface{}, p []pathStep) {
		if len(p) > 0 {
			if eq, err := equals(Decode(v), want, eqMode{}); err == nil && eq {
				out = append(out, append([]pathStep(nil), p...))
			}
		}
		switch x := v.(type) {
		case map[string]interface{}:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(x[k], append(p, pathStep{key: k, idx: -1}))
			}
		case []interface{}:
			for i, e := range x {
				walk(e, append(p, pathStep{idx: i}))
			}
		}
	}
	walk(root, nil)
	return out
}

func lastKey(p []pathStep) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i].idx < 0 {
			return p[i].key
		}
	}
	return ""
}

// rank orders equal observables: the request the model sent (http) before the
// call result, then the shallower path.
func rank(p []pathStep) int {
	r := 1000
	if len(p) > 0 && p[0].key == "http" {
		r = 0
	}
	return r + len(p)
}

// choosePath picks the observable an assertion is about: the only holder of
// the received value, or, among several, those whose last key the source
// expression names, then the best ranked one when it is unique. The same
// value at several places (the request body, which the result also echoes)
// is one observable; a coincidental equality stays ambiguous and the
// assertion is not proved.
func choosePath(cands [][]pathStep, src string) ([]pathStep, string) {
	switch len(cands) {
	case 0:
		return nil, "the received value is not in any recorded observable (derived value)"
	case 1:
		return cands[0], ""
	}
	pool := cands
	var keep [][]pathStep
	for _, p := range cands {
		if last := lastKey(p); last != "" && regexp.MustCompile(`\b`+regexp.QuoteMeta(last)+`\b`).MatchString(src) {
			keep = append(keep, p)
		}
	}
	if len(keep) == 1 {
		return keep[0], ""
	}
	if len(keep) > 1 {
		pool = keep
	}
	best, n := pool[0], 0
	for _, p := range pool {
		switch {
		case rank(p) < rank(best):
			best, n = p, 1
		case rank(p) == rank(best):
			n++
		}
	}
	if n == 1 || (n > 1 && rank(pool[0]) == rank(best) && n == 1) {
		return best, ""
	}
	var ps []string
	for i, p := range cands {
		if i == 3 {
			ps = append(ps, "...")
			break
		}
		ps = append(ps, fmtPath(p))
	}
	return nil, fmt.Sprintf("%d recorded observables hold the received value (%s)", len(cands), strings.Join(ps, ", "))
}

// checkAssertions links each assertion of a replayed test to an observable of
// the TS recording and checks the Go value at the same path.
func checkAssertions(w tsfixture.WireTest, ts, gv obs, v *recVerdict, errf func(string, ...interface{})) {
	for _, a := range w.Assertions {
		isThrow := strings.HasPrefix(a.Matcher, "toThrow") || hasMod(a.Mods, "rejects")
		if isThrow {
			var idx []int
			for i, c := range w.Calls {
				if c.Error != nil {
					idx = append(idx, i)
				}
			}
			if len(idx) != 1 {
				v.partial("assertion %d (%s): %d calls threw", a.I, a.Matcher, len(idx))
				continue
			}
			gc, _ := gv["calls"].([]interface{})[idx[0]].(map[string]interface{})
			var gerr error
			if e, ok := gc["error"]; ok {
				d := Decode(e)
				if ev, ok := d.(*ErrVal); ok {
					gerr = fmt.Errorf("%s", ev.Message)
				}
			}
			if err := Check(a, Got{Err: gerr}); err != nil {
				v.fail("assertion %d (%s): %v", a.I, a.Matcher, err)
				errf("assertion %d (%s, TS line %d): %v", a.I, a.Matcher, a.Line, err)
			}
			continue
		}
		want := Decode(a.Received)
		if _, undef := want.(Undefined); undef {
			v.partial("assertion %d (%s): received undefined, no observable to link", a.I, a.Matcher)
			continue
		}
		p, why := choosePath(findPaths(ts, want), a.Src)
		if p == nil {
			v.partial("assertion %d (%s, src %q): %s", a.I, a.Matcher, a.Src, why)
			continue
		}
		if len(p) >= 3 && p[0].key == "calls" && p[2].key == "stream" {
			v.partial("assertion %d (%s): on stream parts, which need the stream canonicalisation", a.I, a.Matcher)
			continue
		}
		if len(p) >= 3 && p[0].key == "calls" && p[2].key == "error" {
			v.partial("assertion %d (%s): on a field of the thrown error (%s), which the Go error adapter does not map", a.I, a.Matcher, fmtPath(p))
			continue
		}
		got := lookup(gv, p)
		if err := Check(a, Got{Value: got}); err != nil {
			v.fail("assertion %d (%s, %s): %v", a.I, a.Matcher, fmtPath(p), err)
			errf("assertion %d (%s, TS line %d, path %s, src %q): %v", a.I, a.Matcher, a.Line, fmtPath(p), a.Src, err)
		}
	}
}

// ReplayWire replays the complete records of a provider recording through the
// existing wire engine (tsfixture.ReplayWireTest: same requests, same
// results as TS) and then checks every recorded assertion against the Go
// observables. A record counts as proved only when the wire replay shows no
// difference and every assertion linked and held. Wire differences and failed
// assertions fail the test.
func ReplayWire(t *testing.T, fixture, pkg string, s tsfixture.WireSuite, recs []tsfixture.WireTest) []Result {
	t.Helper()
	tsfixture.GuardWire(t)
	tsfixture.LearnWirePrefixesOf(recs)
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
		rv := &recVerdict{state: StateProved}
		if !w.Complete {
			rv.partial("record is partial: %s", strings.Join(w.Partial, ","))
			merge(v, rv, w.Test)
			continue
		}
		ran := false
		var wireDiffs []string
		var observed bool
		var cur *testing.T
		suite := s
		suite.Observe = func(w2 tsfixture.WireTest, gots []tsfixture.WireGot, srv *tsfixture.WireServer, diffs []string) {
			observed = true
			wireDiffs = diffs
			ts, gv := tsObs(w2), goObs(w2, gots, srv)
			checkAssertions(w2, ts, gv, rv, func(f string, a ...interface{}) { cur.Errorf("%s: "+f, append([]interface{}{w.Key}, a...)...) })
		}
		name := shortKey(w.Key) + "/" + truncate(w.Test, 90)
		t.Run(name, func(t *testing.T) {
			ran, cur = true, t
			defer func() {
				if t.Skipped() && !observed {
					rv.partial("wire replay skipped by the suite")
				}
			}()
			tsfixture.ReplayWireTest(t, pkg, suite, w)
			if t.Failed() {
				rv.fail("wire replay differs from the TS recording")
			}
		})
		if !ran {
			rv.partial("not run")
		}
		if len(wireDiffs) > 0 {
			rv.fail("wire: %s", truncate(strings.Join(wireDiffs, " ; "), 200))
		}
		merge(v, rv, w.Test)
	}
	return results(order, byKey, fixture, t.Name())
}
