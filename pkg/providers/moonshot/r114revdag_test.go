package moonshot

import (
	"runtime"
	"strings"
	"testing"
)

// A shared ladder schema fails closed after the probe copy (65,536 nodes),
// not after the full budget's worth (about 1 GB).
func TestR114revdagMFJSLadderDoesNotBuildTheBudget(t *testing.T) {
	old := mfjsMaxWork
	mfjsMaxWork = old / 8 // round 115: one limit, memory linear in it
	defer func() { mfjsMaxWork = old }()
	m := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	for i := 0; i < 30; i++ {
		m = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": m, "b": m}}
	}
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	_, err := NormalizeJSONSchemaForMFJS(m)
	runtime.ReadMemStats(&b)
	if err == nil || !strings.Contains(err.Error(), "repeats shared subschemas") {
		t.Fatalf("err = %v", err)
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 300 {
		t.Fatalf("allocated %d MB before failing closed", mb)
	}
}
