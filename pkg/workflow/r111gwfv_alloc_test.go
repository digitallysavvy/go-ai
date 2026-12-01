package workflow

import (
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r111gwfvLoopItemsTwo is the shape of the open round-111 medium: an anyOf of
// a string and an array of itself, reached through a "$ref" at every level.
const r111gwfvLoopItemsTwo = `{"$defs":{"t":{"anyOf":[{"type":"string"},{"type":"array","items":{"$ref":"#/$defs/t"}}]}},"$ref":"#/$defs/t"}`

// r111gwfvMeasure walks v against sch and returns the issues, the bytes the
// walk allocated (runtime TotalAlloc delta; no wall clock) and the schema
// applications it counted.
func r111gwfvMeasure(sch string, v interface{}) (issues []string, bytes uint64, steps int) {
	s := r110wfvJS(sch)()
	ajvHook = func(ev ajvEvent) {
		if ev.kind == 's' || ev.kind == 'h' {
			steps = ev.steps
		}
	}
	defer func() { ajvHook = nil }()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	issues = ajvCollect(v, s, nil, "data", ajvOptions{})
	runtime.ReadMemStats(&after)
	return issues, after.TotalAlloc - before.TotalAlloc, steps
}

// r111gwfvChain is an array nested n levels deep around a number: every level
// fails the string branch and the array branch of r111gwfvLoopItemsTwo.
func r111gwfvChain(n int) interface{} {
	var v interface{} = 1.0
	for i := 0; i < n; i++ {
		v = []interface{}{v}
	}
	return v
}

// r111gwfvFuzzInput rebuilds the (value, schema) pair of a
// FuzzValidateSerializableToolInputV052 input the way the target does.
func r111gwfvFuzzInput(t *testing.T, data []byte) (interface{}, map[string]interface{}) {
	t.Helper()
	kinds, shapes := r110wfvKinds(), r110wfvShapes()
	sh := shapes[(int(data[3])<<8|int(data[4]))%len(shapes)]
	var v interface{}
	if data[0] == 0 {
		v = kinds[(int(data[1])<<8|int(data[2]))%len(kinds)].build()
	} else {
		v = adversarial.Decode(data[5:])
	}
	return sh.place(v), sh.schema()
}

// r111gwfvAllocBound is the most a walk of these inputs may allocate. The
// walk is linear: a 20,000-level chain takes a few tens of MB (the input view
// and one path node and issue per level); before the fix it allocated 8.5 GB
// (every level copied every issue below it and formatted its whole path).
const r111gwfvAllocBound = 256 << 20

// TestR111gwfvFuzzOpenInputsAreLinear: the two inputs of the open round-111
// medium (fuzz inputs 664f35667aeefb3e and b7e148d40126ba92) walk within an
// allocation bound that no wall clock decides, and their issues stay the
// ones the walk gave before.
func TestR111gwfvFuzzOpenInputsAreLinear(t *testing.T) {
	inputs := map[string][]byte{
		"664f35667aeefb3e": []byte("r*'\xe20020000"),
		"b7e148d40126ba92": []byte("\x00C\x00\x00\xa1"),
	}
	for name, data := range inputs {
		v, sch := r111gwfvFuzzInput(t, data)
		hook := 0
		ajvHook = func(ev ajvEvent) {
			if ev.kind == 's' || ev.kind == 'h' {
				hook = ev.steps
			}
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		got := ajvCollect(v, sch, nil, "data", ajvOptions{})
		runtime.ReadMemStats(&after)
		ajvHook = nil
		alloc := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: %d issues, %d steps, %d MB allocated", name, len(got), hook, alloc>>20)
		if alloc > r111gwfvAllocBound {
			t.Errorf("%s: allocated %d MB, bound %d MB: issue construction is not linear", name, alloc>>20, r111gwfvAllocBound>>20)
		}
		want := r111grefAjvCollect(v, sch, nil, "data", r111grefAjvOptions{})
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("%s: issues differ from the reference walk (%d vs %d issues)", name, len(got), len(want))
		}
	}
}

// TestR111gwfvAllocGrowsLinearly: doubling the depth of a failing chain may
// at most a little more than double the bytes allocated and the steps taken
// (a quadratic walk quadruples them).
func TestR111gwfvAllocGrowsLinearly(t *testing.T) {
	_, b1, s1 := r111gwfvMeasure(r111gwfvLoopItemsTwo, r111gwfvChain(2500))
	_, b2, s2 := r111gwfvMeasure(r111gwfvLoopItemsTwo, r111gwfvChain(5000))
	t.Logf("n=2500: %d KB, %d steps; n=5000: %d KB, %d steps", b1>>10, s1, b2>>10, s2)
	if float64(b2) > 2.6*float64(b1) {
		t.Errorf("bytes allocated grew %.1fx for 2x depth (%d to %d): not linear", float64(b2)/float64(b1), b1, b2)
	}
	if float64(s2) > 2.2*float64(s1) {
		t.Errorf("steps grew %.1fx for 2x depth (%d to %d): not linear", float64(s2)/float64(s1), s1, s2)
	}
}
