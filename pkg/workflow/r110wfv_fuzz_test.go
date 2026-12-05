package workflow

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// FuzzValidateSerializableToolInputV052 is the differential matrix as a fuzz
// target: a seed picks a matrix kind and shape (two bytes each); any other
// input is decoded by the adversarial decoder and run against a shape. Every
// case goes through r110wfvEvaluate (watchdog, v0.5.2 oracle, checked rules).
func FuzzValidateSerializableToolInputV052(f *testing.F) {
	kinds, shapes := r110wfvKinds(), r110wfvShapes()
	for i := range kinds {
		f.Add([]byte{0, byte(i >> 8), byte(i), 0, byte(i % len(shapes))})
	}
	for j := range shapes {
		f.Add([]byte{0, 0, byte(j % len(kinds)), byte(j >> 8), byte(j)})
	}
	skipped := r110wfvSkippedOnce(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 5 {
			return
		}
		sh := shapes[(int(data[3])<<8|int(data[4]))%len(shapes)]
		var k r110wfvKind
		if data[0] == 0 {
			k = kinds[(int(data[1])<<8|int(data[2]))%len(kinds)]
		} else {
			v := adversarial.Decode(data[5:])
			k = r110wfvKind{name: "fuzz-decoded", build: func() interface{} { return v }}
			if sh.cyclic || sh.explosive {
				return
			}
			sh.only = nil
		}
		if k.heavy && !sh.light {
			return // heavy kinds run against the light shapes only (as in the matrix)
		}
		if len(sh.only) > 0 && !r110wfvIn(sh.only, k.name) {
			// An exponential schema DAG costs steps in proportion to the input
			// (8 s for 100,000 values at 24 levels): the matrix runs it on
			// small kinds only, and so does this target (see the r110wfv report).
			return
		}
		if r110wfvRace && (k.heavy || r110wfvRaceDeferredKinds[k.name]) {
			t.Skip("heavy kind: replayed without -race")
		}
		c := r110wfvCase{kind: k, shape: sh}
		_, recorded := skipped[k.name+"\t"+sh.name]
		if k.name == "fuzz-decoded" || (k.cyclic || sh.cyclic || sh.explosive) && !recorded {
			// Arbitrary bytes, or a cyclic / explosive pair outside the matrix
			// (v0.5.2 not confirmed safe there): only the crash / hang / time
			// policy applies.
			cur, cost := r110wfvGuard(func() r110wfvResult { return r110wfvCurrentCapped(sh.schema(), sh.place(k.build())) })
			if cur.class == "panic" || cur.class == "hang" || cost.over() != "" {
				t.Fatalf("%s: current %s %q (%s)", c.name(), cur.class, cur.text, cost.over())
			}
			return
		}
		o := r110wfvEvaluate(c, skipped)
		if o.fail != "" && !r110wfvRowKind(k.name) {
			t.Fatalf("%s: %s", c.name(), o.fail)
		}
		if o.fail != "" && (strings.HasPrefix(o.fail, "current ") || strings.Contains(o.fail, "reported as a cycle")) {
			t.Fatalf("%s: %s", c.name(), o.fail) // crash, hang, time or a false cycle: never explained by a row
		}
	})
}

func r110wfvSkippedOnce(f *testing.F) map[string]string {
	rows, err := r110wfvReadSkippedFile()
	if err != nil {
		f.Fatalf("r110wfv: %v", err)
	}
	return rows
}

// r110wfvRowKind reports whether the kind has a judged row in
// v052_differences.tsv (an unencodable value, NaN, 1e300): its verdict at a
// pair outside the matrix is that judgement's, not a new difference.
func r110wfvRowKind(kind string) bool {
	rows, _ := r110wfvLoadRows()
	for _, r := range rows {
		if r.kind == kind {
			return true
		}
	}
	return false
}
