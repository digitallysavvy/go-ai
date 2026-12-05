package providers_test

// Round 118 (coordinator item 3): function-tool providerOptions on the xAI and
// DeepSeek Responses models. Neither reads a function tool's options (xAI reads
// typed provider-tool configs, DeepSeek reads none), so the generated wrong-kind
// values at {whole options, openai / xai / deepseek member, nested keys of the
// OpenAI readers: allowedCallers, deferLoading, namespace} must not change the
// request, never panic, and an error carries zero requests. If a reader is added
// later this test fails until it validates its options like P1-2.

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR118providersXAIDeepSeekFunctionToolOptionsAreNotRead(t *testing.T) {
	type S string
	var nilMap map[string]interface{}
	pool := map[string]interface{}{
		"nil": nil, "typed-nil": nilMap, "string": "x", "typed-string": S("x"), "int": 1, "bool": true, "list": []interface{}{"a"},
		"object": map[string]interface{}{"a": 1}, "empty": map[string]interface{}{},
	}
	for _, dir := range []string{"xai", "deepseek"} {
		rig, err := r116newRig(dir)
		if err != nil {
			t.Fatal(err)
		}
		var lm provider.LanguageModel
		switch dir {
		case "xai":
			lm, err = rig.p.LanguageModel("grok-4")
		default:
			lm, err = rig.p.(interface {
				ResponsesModel(string) (provider.LanguageModel, error)
			}).ResponsesModel("deepseek-chat")
		}
		if err != nil {
			rig.stop()
			t.Fatalf("%s: %v", dir, err)
		}
		call := func(po interface{}) (string, int, error) {
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			tool := types.Tool{Name: "fn", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}
			_, e := lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}})
			return r116normBodies(confBodies(rig.srv.Requests())), len(rig.srv.Requests()), e
		}
		base, n, _ := call(nil)
		if n == 0 {
			rig.stop()
			t.Fatalf("%s: no baseline request", dir)
		}
		for vn, v := range pool {
			for pn, po := range map[string]interface{}{
				"whole": v, "openai": map[string]interface{}{"openai": v}, "family": map[string]interface{}{dir: v},
				"allowedCallers": map[string]interface{}{"openai": map[string]interface{}{"allowedCallers": v}},
				"deferLoading":   map[string]interface{}{"openai": map[string]interface{}{"deferLoading": v}},
				"namespace":      map[string]interface{}{"openai": map[string]interface{}{"namespace": v}},
			} {
				body, n, e := call(po)
				if e != nil && n == 0 {
					continue // an error before any request is allowed
				}
				if body != base {
					t.Errorf("%s: function tool options %s=%s changed the request (a reader exists: validate it like P1-2)", dir, pn, vn)
				}
			}
		}
		rig.stop()
	}
}
