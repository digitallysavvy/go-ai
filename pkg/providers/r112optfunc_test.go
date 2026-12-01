package providers_test

// R112 optfunc: a func or chan member of a provider-options object is
// omitted (as JSON.stringify omits it) and every other option still applies.
// Tool results, tool inputs and message content keep the error (r111tail).
//
// The cells reuse the options-equal-maps registry (optCases): for each
// registered options struct (every provider family and model kind that reads
// provider options) one option that changes the request is chosen, then the
// same options plus one func / chan / typed nil func member (an unknown key,
// and a known pass-through key where the struct has an any / map[string]any
// field) must give exactly the requests of the options without that member.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/reflectfill"
)

type r112optfuncKind struct {
	name string
	val  func() interface{}
}

func r112optfuncKinds() []r112optfuncKind {
	return []r112optfuncKind{
		{"func", func() interface{} { return func() {} }},
		{"chan", func() interface{} { return make(chan int) }},
		{"nilfunc", func() interface{} { var f func(); return f }},
	}
}

func r112optfuncRequests(out string) int {
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "GET ") || strings.HasPrefix(l, "POST ") || strings.HasPrefix(l, "PUT ") ||
			strings.HasPrefix(l, "PATCH ") || strings.HasPrefix(l, "DELETE ") {
			n++
		}
	}
	return n
}

func r112optfuncPassThrough(t reflect.Type) bool {
	if t.Kind() == reflect.Interface {
		return true
	}
	return t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.Interface
}

func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	exc := optExceptions(t)
	cells, vacuous := 0, 0
	for _, c := range optCases() {
		c := c
		st := optStructType(c)
		key := optTypeKey(st)
		if exc[key]["case"] != "" {
			continue
		}
		t.Run(optSubtestName(key), func(t *testing.T) {
			rec := newOptRecorder(t, c.Reply)
			run := func(po interface{}) string {
				return optSafely(t, key, func() string {
					return c.Sink(t, rec, map[string]interface{}{c.Key: po})
				})
			}
			mapOf := func(v interface{}) map[string]interface{} {
				if c.MapForm != nil {
					return c.MapForm(v)
				}
				return optJSONMap(t, v)
			}
			wrap := func(inner interface{}) interface{} {
				if c.Wrap != nil {
					return c.Wrap(inner)
				}
				return inner
			}
			empty := run(map[string]interface{}{})
			var real map[string]interface{}
			var realOut string
			var passKey string
			var passOpt map[string]interface{}
			tries := []reflectfill.Config{{Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 2}, {Seed: 3}}
			for _, cfg := range tries {
				reflectfill.Each(st, cfg, func(f reflectfill.Field, p interface{}) {
					if f.JSONKey == "" || (real != nil && passOpt != nil) {
						return
					}
					pv := reflect.ValueOf(p)
					if v, ok := c.Set[f.Path]; ok {
						pv.Elem().FieldByIndex(f.Index).Set(reflect.ValueOf(v))
					}
					if c.Prep != nil {
						c.Prep(p, f.Path)
					}
					optClampInts(pv)
					m := mapOf(wrap(p))
					out := run(m)
					if r112optfuncRequests(out) == 0 || out == empty {
						return
					}
					if real == nil {
						real, realOut = m, out
					}
					if passOpt == nil && r112optfuncPassThrough(f.Type) {
						if _, ok := m[f.JSONKey].(map[string]interface{}); ok {
							passKey, passOpt = f.JSONKey, m
						}
					}
				})
			}
			if real == nil {
				vacuous++
				t.Skipf("%s: no option of this struct changes the request through the harness sink", key)
			}
			clone := func(m map[string]interface{}) map[string]interface{} {
				o := map[string]interface{}{}
				for k, v := range m {
					o[k] = v
				}
				return o
			}
			for _, k := range r112optfuncKinds() {
				cells++
				m := clone(real)
				m["zzzExtra"] = k.val()
				if got := run(m); got != realOut {
					t.Errorf("CELL FAIL %s unknown-key %s: a %s member changed the request.\n  want: %s\n  got:  %s", key, k.name, k.name, realOut, got)
				}
			}
			if passOpt != nil {
				inner, _ := passOpt[passKey].(map[string]interface{})
				for _, k := range r112optfuncKinds() {
					cells++
					m := clone(passOpt)
					in := map[string]interface{}{}
					for a, b := range inner {
						in[a] = b
					}
					want := run(passOpt)
					in["zzzExtra"] = k.val()
					m[passKey] = in
					if got := run(m); got != want {
						t.Errorf("CELL FAIL %s pass-through %q %s: a %s member changed the request.\n  want: %s\n  got:  %s", key, passKey, k.name, k.name, want, got)
					}
				}
			}
		})
	}
	t.Log(fmt.Sprintf("r112optfunc cells=%d vacuous-structs=%d", cells, vacuous))
}

// TestR112optfuncEveryFamilyOmitsFuncMember runs every provider family and
// every model kind / method of the conformance matrix: a func, chan or typed
// nil func member of providerOptions[<family>] (unknown key, and as a member
// of the pass-through keys the language models read) must send the same
// requests as the options without that member.
func TestR112optfuncEveryFamilyOmitsFuncMember(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	type pos struct {
		name string
		with func(k interface{}) map[string]interface{}
		base map[string]interface{}
	}
	positions := func(dir string) []pos {
		o := func(m map[string]interface{}) map[string]interface{} { return map[string]interface{}{dir: m} }
		e := map[string]interface{}{}
		return []pos{
			{"unknown-key", func(k interface{}) map[string]interface{} { return o(map[string]interface{}{"zzzExtra": k}) }, o(e)},
			{"user", func(k interface{}) map[string]interface{} { return o(map[string]interface{}{"user": k}) }, o(e)},
			{"temperature", func(k interface{}) map[string]interface{} { return o(map[string]interface{}{"temperature": k}) }, o(e)},
			{"metadata-member", func(k interface{}) map[string]interface{} {
				return o(map[string]interface{}{"metadata": map[string]interface{}{"a": k}})
			}, o(map[string]interface{}{"metadata": map[string]interface{}{}})},
			{"extra_body-member", func(k interface{}) map[string]interface{} {
				return o(map[string]interface{}{"extra_body": map[string]interface{}{"x": k}})
			}, o(map[string]interface{}{"extra_body": map[string]interface{}{}})},
			{"thinking-member", func(k interface{}) map[string]interface{} {
				return o(map[string]interface{}{"thinking": map[string]interface{}{"x": k}})
			}, o(map[string]interface{}{"thinking": map[string]interface{}{}})},
		}
	}
	var mu sync.Mutex
	var failures []string
	cells := 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cs, err := confCells(dir)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, cell := range cs {
			key := cell.Kind + "/" + cell.Method
			if seen[key] {
				continue
			}
			seen[key] = true
			for _, p := range positions(dir) {
				bc := r111prov2Call{po: p.base}
				base := r111prov2Run(dir, cell.Kind, cell.Method, &bc)
				for _, k := range r112optfuncKinds() {
					c := r111prov2Call{po: p.with(k.val())}
					o := r111prov2Run(dir, cell.Kind, cell.Method, &c)
					mu.Lock()
					cells++
					switch {
					case o.pnc != "" || o.hang != "":
						failures = append(failures, fmt.Sprintf("%s %s %s %s: crash", dir, key, p.name, k.name))
					case o.reqs != base.reqs || (o.err == nil) != (base.err == nil) || o.bodies != base.bodies:
						failures = append(failures, fmt.Sprintf("%s %s %s %s: requests %d (want %d), err %v (want %v)\n  got:  %s\n  want: %s", dir, key, p.name, k.name, o.reqs, base.reqs, o.err, base.err, o.bodies, base.bodies))
					}
					mu.Unlock()
				}
			}
		}
	}
	if cells < 1000 {
		t.Errorf("only %d cells ran: the sweep lost its providers", cells)
	}
	t.Logf("%d cells", cells)
	sort.Strings(failures)
	for _, f := range failures {
		t.Error("CELL FAIL " + f)
	}
}
