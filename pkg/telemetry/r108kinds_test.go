package telemetry

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR108kindsTelemetryWalkersAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "getProviderUsageAttributes", 600, func(v interface{}) interface{} {
		kvs := getProviderUsageAttributes(map[string]interface{}{"a": v, "b": map[string]interface{}{"c": v}}, "p")
		out := make([]string, len(kvs))
		for i, kv := range kvs {
			out[i] = fmt.Sprint(kv.Key, "=", kv.Value.AsString())
		}
		return out
	})
	r108kindsRun(t, "redactByokValue", 600, func(v interface{}) interface{} {
		return []interface{}{redactByokValue(v), redactByokValue(map[string]interface{}{"a": v, "b": []interface{}{v}})}
	})
	r108kindsRun(t, "legacyMergeObjects", 600, func(v interface{}) interface{} {
		return legacyMergeObjects(map[string]interface{}{"o": map[string]interface{}{"k": v}}, map[string]interface{}{"o": map[string]interface{}{"k": v}, "p": v})
	})
	r108kindsRun(t, "toolErrorText", 600, func(v interface{}) interface{} {
		return []string{toolErrorText(types.ToolErrorContent{Error: v}), r108kindsRender(legacyV4ToolError(types.ToolErrorContent{Error: v}))}
	})
	r108kindsRun(t, "runtimeContextAccumulator", 600, func(v interface{}) interface{} {
		a := &runtimeContextAccumulator{index: map[string]int{}}
		a.add("ctx", v)
		a.add("obj", map[string]interface{}{"a": v, "b": []interface{}{v, v}})
		out := make([]string, len(a.attrs))
		for i, kv := range a.attrs {
			out[i] = fmt.Sprint(kv.Key, "=", kv.Value.AsString(), a.valid[i])
		}
		return out
	})
}
