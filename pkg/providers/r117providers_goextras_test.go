package providers_test

// Round 117, providers slice: options the Go provider reads that TS does not
// (so the TS option sweep cannot reach them) must fail the call when they have
// the wrong type, never vanish. Found by the wrong-type sweep
// (R116_WRONGTYPE_TSV): a key read with one JSON kind and ignored with the
// rest.

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR117providersGoExtraOptionsWrongType(t *testing.T) {
	for _, dir := range []string{"openresponses", "quiverai"} {
		rig, err := r116newRig(dir)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		defer rig.stop()
		for _, key := range []string{"logprobs", "textVerbosity"} {
			for name, v := range map[string]interface{}{"string": "zzbogus", "list": l("x"), "object": o("a", "b"), "bool": true, "number": float64(3)} {
				if (key == "logprobs" && (name == "bool" || name == "number")) || (key == "textVerbosity" && name == "string") {
					continue // the kinds the option takes
				}
				c := &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{key: v}, "openResponses": map[string]interface{}{key: v}}, messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}
				out := rig.run("language", "generate", c)
				if out.reqs > 0 && out.err == nil {
					t.Errorf("%s %s=%s: sent %d requests without an error", dir, key, name, out.reqs)
				}
				if out.err == nil && out.reqs == 0 {
					t.Errorf("%s %s=%s: no request and no error", dir, key, name)
				}
				if out.reqs > 0 {
					t.Errorf("%s %s=%s: request sent (error: %v)", dir, key, name, out.err)
				}
			}
		}
	}
}
