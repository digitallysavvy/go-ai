package cycleguard

import "testing"

// cycleWalk.walk:1: under a test step bound every walker panics with the
// bound's value once it has taken more steps than the bound (the model tests
// rely on it to catch unbounded work).
func TestR116crcore3StepBoundTrips(t *testing.T) {
	defer SetStepBoundForTest(5)()
	list := make([]interface{}, 40)
	for i := range list {
		list[i] = i
	}
	for name, walk := range map[string]func(){
		"Check":           func() { _ = Check(list) },
		"CheckContainers": func() { _ = CheckContainers(list) },
	} {
		func() {
			defer func() {
				if r := recover(); !IsStepBound(r) {
					t.Errorf("%s: recovered %v, want the step bound's panic", name, r)
				}
			}()
			walk()
		}()
	}
}
