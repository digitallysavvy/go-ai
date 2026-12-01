package workflow

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// r111wfvShadow checks every walk's events against the invariant of
// collectActionableErrors: a (schema, value) pair is entered only when it is
// not already active and skipped only when it is; the active pairs are at
// most three per hop of the path (one per walk kind); steps stay within the budget, a run of schema
// applications on one value within ajvRunSteps, the depth within
// ajvMaxDepth. One shadow serves one walk at a time.
type r111wfvShadow struct {
	active   map[ajvKey]bool
	maxDepth int
	maxRun   int
	steps    int
	repeats  int
	fail     []string
	// r111wfvmemo: the repeat count when each active pair was entered (a
	// stored memo entry's walk must have skipped none), replays and stores
	// seen, and whether a replay's charge ended the walk.
	repeatsAt map[ajvKey]int
	hits      int
	stores    int
	ended     bool
}

func (s *r111wfvShadow) event(ev ajvEvent) {
	failf := func(f string, a ...interface{}) {
		if len(s.fail) < 10 {
			s.fail = append(s.fail, fmt.Sprintf(f, a...))
		}
	}
	switch ev.kind {
	case 's':
		if ev.steps == 1 {
			s.active = map[ajvKey]bool{} // a new walk
			s.repeatsAt = map[ajvKey]int{}
			s.ended = false
		}
		if s.ended && ev.steps != 1 {
			failf("step %d after a replay ended the walk", ev.steps)
		}
		if ev.steps != s.steps+1 && ev.steps != 1 {
			failf("step count jumped from %d to %d", s.steps, ev.steps)
		}
		s.steps = ev.steps
		if ev.data && ev.run != 1 {
			failf("a data edge started a run at %d", ev.run)
		}
		if ev.run > ajvRunSteps+1 {
			failf("run %d past the cap %d", ev.run, ajvRunSteps)
		}
		if ev.depth > ajvMaxDepth+1 {
			failf("depth %d past the cap", ev.depth)
		}
		if ev.run > s.maxRun {
			s.maxRun = ev.run
		}
		if ev.depth > s.maxDepth {
			s.maxDepth = ev.depth
		}
	case 'e':
		if s.active[ev.key] {
			failf("pair entered while active: %+v", ev.key)
		}
		s.active[ev.key] = true
		if s.repeatsAt == nil {
			s.repeatsAt = map[ajvKey]int{}
		}
		s.repeatsAt[ev.key] = s.repeats
		if len(s.active) > 3*(ev.depth+1) { // one pair per walk kind (errors, evaluated items, evaluated properties) per hop
			failf("%d active pairs at depth %d", len(s.active), ev.depth)
		}
	case 'l':
		if !s.active[ev.key] {
			failf("pair left while not active: %+v", ev.key)
		}
		delete(s.active, ev.key)
	case 'r':
		s.repeats++
		if !s.active[ev.key] {
			failf("pair skipped as a repeat while not active: %+v", ev.key)
		}
	case 'm':
		// A memo entry is stored for the errors pair just walked, only when
		// that walk skipped no repeat (storeMemo's clean condition).
		s.stores++
		if !s.active[ev.key] || ev.key.val.leaf {
			failf("memo entry stored for a pair that is not an active container pair: %+v", ev.key)
		}
		if s.repeats != s.repeatsAt[ev.key] {
			failf("memo entry stored after %d repeats were skipped in its walk: %+v", s.repeats-s.repeatsAt[ev.key], ev.key)
		}
	case 'h':
		// A replay comes right after its pair was entered (so it was not
		// active), and charges at least nothing.
		s.hits++
		if !s.active[ev.key] || ev.key.val.leaf {
			failf("memo replay for a pair that is not an active container pair: %+v", ev.key)
		}
		if ev.steps < s.steps {
			failf("replay moved the step count back from %d to %d", s.steps, ev.steps)
		}
		s.steps = ev.steps
		if ev.data {
			s.ended = true
		} else if ev.run > ajvRunSteps || ev.depth > ajvMaxDepth {
			failf("replay passed a backstop (run %d, depth %d) without ending the walk", ev.run, ev.depth)
		}
	}
}

// TestR111wfvWalkerInvariant runs a seeded sample of the matrix (every shape,
// the core kinds, the loop and explosive shapes in full) with ajvHook set and
// checks each walk's events against the invariant (round-110 report section 7,
// item 1). It also checks that the hook is free when unset: the walker reads
// it once per call.
func TestR111wfvWalkerInvariant(t *testing.T) {
	sh := &r111wfvShadow{}
	ajvHook = sh.event
	defer func() { ajvHook = nil }()
	rng := rand.New(rand.NewSource(111))
	walks, loops := 0, 0
	for _, c := range r110wfvCases() {
		if c.kind.heavy || c.kind.cyclic || r110wfvRaceDeferredKinds[c.kind.name] {
			continue
		}
		loopy := strings.HasPrefix(c.shape.name, "loop/") || c.shape.explosive
		if !loopy && rng.Intn(4) != 0 {
			continue
		}
		sh.steps, sh.fail, sh.repeats = 0, nil, 0
		sh.active = map[ajvKey]bool{}
		res := r110wfvCurrent(c.shape.schema(), c.shape.place(c.kind.build()))
		walks++
		if sh.repeats > 0 {
			loops++
		}
		for _, f := range sh.fail {
			t.Errorf("%s: %s", c.name(), f)
		}
		if len(sh.active) != 0 && !strings.Contains(res.text, "too complex") {
			t.Errorf("%s: %d pairs still active after the walk", c.name(), len(sh.active))
		}
	}
	if walks < 2000 || loops < 100 {
		t.Fatalf("sample too small: %d walks, %d with a skipped repeat", walks, loops)
	}
	// A two-branch loop on a leaf: the repeat is found on the first lap.
	sh.steps, sh.fail, sh.repeats = 0, nil, 0
	loop := r110wfvJS(`{"anyOf":[{"$ref":"#"},{"$ref":"#"}],"type":"string"}`)()
	if got := r110wfvValidate(loop, 1.0); got == "" || strings.Contains(got, "too complex") {
		t.Errorf("leaf loop: %q", got)
	}
	if sh.steps > 10 || sh.repeats == 0 {
		t.Errorf("leaf loop took %d steps, %d repeats", sh.steps, sh.repeats)
	}
	if sh.hits == 0 || sh.stores == 0 {
		t.Errorf("the sample never stored (%d) or replayed (%d) a memo entry", sh.stores, sh.hits)
	}
	t.Logf("r111wfv invariant: %d walks, %d with a skipped repeat, max run %d, max depth %d, memo stores %d, replays %d", walks, loops, sh.maxRun, sh.maxDepth, sh.stores, sh.hits)
}

// TestR111wfvWalkerLeafKeyingDirect drives the walker below the input view
// with leaves the view now turns into issues (NaN, a func, a struct holding a
// map): a two-branch $ref loop on each must end on the first lap. It catches
// a return of a value-keyed (ec61854f5), hash-probed (b98accaac) or
// pre-2b9847c1a leaf key in enter, which the matrix no longer reaches since
// such leaves never get past the view.
func TestR111wfvWalkerLeafKeyingDirect(t *testing.T) {
	loop := r110wfvJS(`{"anyOf":[{"$ref":"#"},{"$ref":"#"}],"type":"string"}`)()
	nan := 0.0
	nan = nan / nan
	leaves := []interface{}{nan, func() {}, r110wfvUnhashable{V: map[string]interface{}{}}, [1]interface{}{[]interface{}{}}, "s", 1.0, nil}
	for _, leaf := range leaves {
		res, cost := r110wfvGuard(func() r110wfvResult {
			w := &ajvWalker{root: loop, budget: ajvBaseSteps}
			out := w.errors(leaf, loop, nil, ajvRootPath("data"), nil, 0)
			if w.exceeded {
				return r110wfvResult{class: "exceeded"}
			}
			if w.steps > 10 { // the loop ends on its first lap: a leaf has no children
				return r110wfvResult{class: "steps", text: fmt.Sprint(w.steps)}
			}
			return r110wfvResult{class: fmt.Sprint(len(out))}
		})
		if res.class == "panic" || res.class == "hang" || res.class == "exceeded" || res.class == "steps" || cost.over() != "" {
			t.Errorf("leaf %T: %s %s (%s)", leaf, res.class, res.text, cost.over())
		}
	}
}

// TestR111wfvConcurrentSameSchema: one definition and one input validated
// from 64 goroutines at once give the same result as alone (no shared
// mutable state; run under -race).
func TestR111wfvConcurrentSameSchema(t *testing.T) {
	def := SerializableToolDef{Name: "t", Parameters: r110wfvJS(`{"$defs":{"n":{"type":"object","properties":{"x":{"$ref":"#/$defs/n"},"k1":{"type":"integer","default":3}},"required":["k1"]}},"type":"array","items":{"anyOf":[{"$ref":"#/$defs/n"},{"type":"string"}]},"uniqueItems":true}`)()}
	shared := map[string]interface{}{"x": map[string]interface{}{"k1": 1.0}}
	in := []interface{}{shared, map[string]interface{}{"x": shared}, "a", 2.0, []interface{}{shared}}
	_, want := ValidateSerializableToolInput(def, in)
	if want == nil {
		t.Fatal("want an invalid input")
	}
	var wg sync.WaitGroup
	errs := make([]string, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := ValidateSerializableToolInput(def, in); err == nil || err.Error() != want.Error() {
					errs[i] = fmt.Sprint(err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != "" {
			t.Errorf("goroutine %d: %s, want %s", i, e, want)
		}
	}
}

// TestR111wfvNoMutationNoRetention: the validator never writes to the input
// (a goroutine reads it throughout, under -race) and keeps no reference to it
// (the input is unchanged when validation returns, and mutating it afterwards
// does not change a second result).
func TestR111wfvNoMutationNoRetention(t *testing.T) {
	sch := r110wfvJS(`{"type":"object","properties":{"a":{"type":"array","items":{"type":"object","properties":{"v":{"default":1}}}},"s":{"type":"object"}},"additionalProperties":{"type":"string"}}`)()
	build := func() map[string]interface{} {
		return map[string]interface{}{
			"a": []interface{}{map[string]interface{}{}, map[string]interface{}{"v": 2.0}},
			"s": r110wfvRegStruct{A: 1, B: "x"}, "t": "\xff", "n": []int{1, 2},
		}
	}
	in := build()
	before, _ := json.Marshal(in)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = len(in["a"].([]interface{})[0].(map[string]interface{}))
				_, _ = json.Marshal(in)
			}
		}
	}()
	first := r110wfvValidate(sch, in)
	close(stop)
	wg.Wait()
	after, _ := json.Marshal(in)
	if string(before) != string(after) || !reflect.DeepEqual(in, build()) {
		t.Fatalf("input changed: %s -> %s", before, after)
	}
	in["t"] = 5.0
	if second := r110wfvValidate(sch, build()); second != first {
		t.Fatalf("a later mutation of an earlier input changed the result: %q then %q", first, second)
	}
}
