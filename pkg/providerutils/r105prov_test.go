package providerutils

import (
	"encoding/json"
	"strings"
	"testing"
)

type r105provNamedList []interface{}

// A real cycle repeats (pointer, length, type): through a view of another
// length, a named slice type, a map held by a pointer, a map inside a list,
// typed maps. Each ends where it closes, and the encoder reports a cycle (not
// the depth cap, which would take 10000 levels).
func TestR105provCycleKeyStillCutsEveryRealCycle(t *testing.T) {
	views := make([]interface{}, 3)
	views[0] = views[:2]
	views[1] = views[:1]
	views[2] = views
	named := make(r105provNamedList, 2)
	named[0] = []interface{}(named)
	named[1] = named
	pm := map[string]interface{}{}
	pm["p"] = &pm
	viaList := map[string]interface{}{}
	viaList["l"] = []interface{}{viaList}
	typed := []map[string]interface{}{{}}
	typed[0]["x"] = typed
	for name, v := range map[string]interface{}{"views": views, "named": named, "ptrmap": &pm, "list": viaList, "typed": typed} {
		cleaned, ok := cleanOptionValue(map[string]interface{}{"v": v})
		if !ok {
			t.Errorf("%s: value reported absent", name)
			continue
		}
		if _, err := json.Marshal(cleaned); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Errorf("%s: err = %v, want the cycle error", name, err)
		}
	}
}
