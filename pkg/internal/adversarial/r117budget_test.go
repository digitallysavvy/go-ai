package adversarial

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// Self-tests of the clone model: it passes a correct sharing-preserving clone
// and fails each wrong one with the property that names it.

type r117budgetCloner struct {
	memo  bool
	merge bool // merge every map into one shared empty-key container (distinct stays distinct is broken)
	alias bool // return the input's slices
	seen  map[uintptr]any
	last  any
	calls int
	stop  chan struct{} // a clone past 200,000 calls blocks here (a hang with bounded memory) until the test ends
}

func (c *r117budgetCloner) clone(v any) any {
	if c.calls++; c.calls > 200000 && c.stop != nil {
		<-c.stop
	}
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return map[string]any{}
		}
		id := reflect.ValueOf(x).Pointer()
		if c.memo {
			if got, ok := c.seen[id]; ok {
				return got
			}
		}
		if c.merge && c.last != nil {
			if _, ok := c.last.(map[string]any); ok && len(x) > 0 {
				return c.last
			}
		}
		out := make(map[string]any, len(x))
		if c.memo {
			c.seen[id] = out
		}
		for k, e := range x {
			out[k] = c.clone(e)
		}
		c.last = out
		return out
	case []any:
		if len(x) == 0 || c.alias {
			return x
		}
		id := reflect.ValueOf(x).Pointer() ^ uintptr(len(x))*0x9E3779B1
		if c.memo {
			if got, ok := c.seen[id]; ok {
				return got
			}
		}
		out := make([]any, len(x))
		if c.memo {
			c.seen[id] = out
		}
		for i, e := range x {
			out[i] = c.clone(e)
		}
		return out
	}
	return v
}

func r117budgetAdapter(name string, mk func() *r117budgetCloner, hang time.Duration) CloneAdapter {
	return CloneAdapter{
		Name: name, Class: ClassJSON, Hang: hang, MaxDepth: 20,
		Call: func(v any) (any, error) { return mk().clone(v), nil },
	}
}

func r117budgetCfg() CloneConfig {
	cfg := StandardCloneConfig(ClassJSON)
	cfg.Random, cfg.Afters = 400, nil
	cfg.Exhaust = cfg.Exhaust[:1]
	cfg.Exhaust[0].N = 3
	return cfg
}

func r117budgetRun(t *testing.T, a CloneAdapter) *CloneStats {
	t.Helper()
	return RunCloneModel(t, a, r117budgetCfg())
}

func TestR117budgetCloneModelAcceptsASharingPreservingClone(t *testing.T) {
	st := r117budgetRun(t, r117budgetAdapter("good", func() *r117budgetCloner {
		return &r117budgetCloner{memo: true, seen: map[uintptr]any{}}
	}, 0))
	if len(st.Failures) != 0 || st.Recipes == 0 {
		t.Errorf("a correct clone failed: %v (%d recipes)", st.Failures, st.Recipes)
	}
}

func TestR117budgetCloneModelCatchesAClonePerPath(t *testing.T) {
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	st := r117budgetRun(t, r117budgetAdapter("perpath", func() *r117budgetCloner { return &r117budgetCloner{stop: stop} }, 3*time.Second))
	if len(st.Failures["C3-shape"]) == 0 {
		t.Errorf("a clone that copies one container per path passed C3: %v", keys(st.Failures))
	}
	if len(st.Failures["C1-hang"]) == 0 {
		t.Errorf("the 2^depth ladder of a per-path clone was not caught by the watchdog: %v", keys(st.Failures))
	}
}

func TestR117budgetCloneModelCatchesMergedContainers(t *testing.T) {
	st := r117budgetRun(t, r117budgetAdapter("merge", func() *r117budgetCloner {
		return &r117budgetCloner{memo: true, merge: true, seen: map[uintptr]any{}}
	}, 0))
	if len(st.Failures["C3-shape"]) == 0 && len(st.Failures["C2-equal"]) == 0 {
		t.Errorf("a clone that merges distinct containers passed: %v", keys(st.Failures))
	}
}

func TestR117budgetCloneModelCatchesAnAliasingClone(t *testing.T) {
	st := r117budgetRun(t, r117budgetAdapter("alias", func() *r117budgetCloner {
		return &r117budgetCloner{memo: true, alias: true, seen: map[uintptr]any{}}
	}, 0))
	var msg string
	for _, f := range st.Failures["C3-shape"] {
		msg = f
		break
	}
	if !strings.Contains(msg, "holds a container of the input") {
		t.Errorf("an aliasing clone was not caught by C5 (%q): %v", msg, keys(st.Failures))
	}
}

func TestR117budgetCloneModelCatchesAMutatingClone(t *testing.T) {
	a := CloneAdapter{Name: "mutate", Class: ClassJSON, Call: func(v any) (any, error) {
		if m, ok := v.(map[string]any); ok {
			m["mutated"] = true
		}
		return v, nil
	}, MayAlias: true}
	st := r117budgetRun(t, a)
	if len(st.Failures["C4-mutation"]) == 0 {
		t.Errorf("a clone that writes into the caller's map passed: %v", keys(st.Failures))
	}
}

func keys(m map[string][]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestR117budgetShapeWalkLinearOnALadder(t *testing.T) {
	r := Ladder(RkMap, 40, 3)
	in := Shared(r)
	if msg := cloneShape(in, in, false, true); msg != "" {
		t.Errorf("the walk of a value against itself: %s", msg)
	}
}
