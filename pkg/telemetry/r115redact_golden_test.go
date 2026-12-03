package telemetry

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Proof A(a): ordinary request and response shapes of every provider family
// the telemetry tests use produce exactly what 8c5fdb72b produced (changed
// flag and bytes), so nothing is over-redacted. The cases named "leak at
// 8c5fdb72b" are the ones that tree passed on with a credential; they must
// now come back without it.
func TestR115redactGoldenAgainst8c5fdb72b(t *testing.T) {
	raw, err := os.ReadFile("testdata/r115redact_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]r115redactGoldenEntry
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range append(r115redactTextCases(), r115redactTypedCases()...) {
		bodies := []interface{}{c.Body}
		if s, ok := c.Body.(string); ok {
			bodies = []interface{}{s, []byte(s), json.RawMessage(s)}
		}
		for i, b := range bodies {
			key := c.Name + "#" + string(rune('0'+i))
			want, ok := golden[key]
			if !ok {
				t.Fatalf("%s: no golden entry", key)
			}
			out, changed := redactBody(b)
			got := r115redactRender(out)
			n++
			if strings.HasPrefix(c.Name, "leak at 8c5fdb72b") {
				if strings.Contains(want.Out, r115redactMarker) && strings.Contains(got, r115redactMarker) {
					t.Errorf("%s: still leaks: %.200s", key, got)
				}
				if !changed {
					t.Errorf("%s: not changed", key)
				}
				continue
			}
			// r116 redact-normal: a re-encoded text keeps its key order (8c5fdb72b
			// sorted the keys), so text outputs compare modulo key order.
			if changed != want.Changed || (got != want.Out && !r116rnSameModuloKeyOrder(got, want.Out)) {
				t.Errorf("%s: differs from 8c5fdb72b\n got  changed=%v %.300s\n want changed=%v %.300s", key, changed, got, want.Changed, want.Out)
			}
		}
	}
	if n < 60 {
		t.Fatalf("only %d golden comparisons", n)
	}
}
