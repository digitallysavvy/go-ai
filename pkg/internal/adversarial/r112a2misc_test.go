package adversarial

import (
	"fmt"
	"strings"
	"testing"
)

type r112a2miscFatal struct {
	testing.TB
	msg string
}

func (f *r112a2miscFatal) Helper()             {}
func (f *r112a2miscFatal) Logf(string, ...any) {}
func (f *r112a2miscFatal) Fatalf(s string, a ...any) {
	f.msg = strings.TrimSpace(sprintf(s, a...))
	panic(f)
}

func sprintf(s string, a ...any) string { return fmt.Sprintf(s, a...) }

// paths counts the root-to-leaf paths of a ladder the way a memo-less walk
// would visit them.
func r112a2miscPaths(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 0
		for _, e := range x {
			n += r112a2miscPaths(e)
		}
		return n
	case []any:
		n := 0
		for _, e := range x {
			n += r112a2miscPaths(e)
		}
		return n
	case *LadderNode:
		if x.A == nil {
			return 1
		}
		return r112a2miscPaths(x.A) + r112a2miscPaths(x.B)
	case LadderNode:
		if x.A == nil {
			return 1
		}
		return r112a2miscPaths(x.A) + r112a2miscPaths(x.B)
	}
	return 1
}

func TestR112a2miscLaddersShareLevelsAndDoubleThePaths(t *testing.T) {
	for _, l := range Ladders {
		for _, k := range []int{1, 5, 10} {
			if got, want := r112a2miscPaths(l.Build(k)), 1<<k; got != want {
				t.Errorf("%s ladder of %d levels has %d paths, want %d", l.Name, k, got, want)
			}
		}
	}
	p := LadderPtr(3)
	if p.A != p.B {
		t.Error("pointer ladder does not share its lower level")
	}
}

func TestR112a2miscAssertLinearStepsRejectsExponentialAndAcceptsLinear(t *testing.T) {
	try := func(run func(levels int) int) (msg string) {
		f := &r112a2miscFatal{}
		defer func() {
			if recover() != nil {
				msg = f.msg
			}
		}()
		AssertLinearSteps(f, "w.walk", "map", 12, 60, run)
		return ""
	}
	if msg := try(func(l int) int { return 4*l + 5 }); msg != "" {
		t.Errorf("a linear walker was rejected: %s", msg)
	}
	msg := try(func(l int) int { return 1 << l })
	for _, want := range []string{"w.walk", "map ladder of 12 levels", "4096 steps", "bound 60"} {
		if !strings.Contains(msg, want) {
			t.Errorf("exponential walker: message %q lacks %q", msg, want)
		}
	}
	// linear at the small size but quadratic growth: the growth check fires
	msg = try(func(l int) int { return l * l / 4 })
	if !strings.Contains(msg, "not linear") {
		t.Errorf("quadratic walker: message %q", msg)
	}
}
