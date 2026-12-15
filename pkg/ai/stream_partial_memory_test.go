package ai

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type r3Item struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func r3ArrayDeltas(n int) []string {
	d := []string{`{"elements":[`}
	for i := 0; i < n; i++ {
		sep := ","
		if i == 0 {
			sep = ""
		}
		d = append(d, fmt.Sprintf(`%s{"id":%d,"name":"n%d"}`, sep, i, i))
	}
	return append(d, `]}`)
}

func r3Heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The built-in ArrayOutput log holds each element once: 2,000 one-element
// publications used to keep a full snapshot slice each (about 54 MB, growing 4x
// per doubling); the whole result, replay buffer included, must stay far below.
func TestPartialLogArrayMemoryIsLinear(t *testing.T) {
	out := ArrayOutput[r3Item](ArrayOutputOptions[r3Item]{ElementSchema: schema.NewSimpleJSONSchema(map[string]any{
		"type": "object", "properties": map[string]any{"id": map[string]any{"type": "number"}, "name": map[string]any{"type": "string"}}, "required": []any{"id", "name"}})})
	const n = 2000
	base := r3Heap()
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r3ArrayDeltas(n)...)), Prompt: "p", Output: out})
	used := int64(r3Heap()) - int64(base)
	count := 0
	for _, err := range r.AllPartialOutputs(context.Background()) {
		if err == nil {
			count++
		}
	}
	if count != n+1 {
		t.Errorf("publications = %d, want %d", count, n+1)
	}
	const bound = 15 << 20
	if used > bound {
		t.Errorf("heap held by the finished result = %.1f MB, want under %d MB", float64(used)/1e6, bound>>20)
	}
	runtime.KeepAlive(r)
}
