package zai

import "testing"

// Round 103: with the Z.AI options read from providerOptions.zai only, the
// shared openai-compatible reasoningEffort still reaches the wire from every
// namespace (TS resolveProviderOptions merges them), the zai namespace wins,
// and user / textVerbosity are dropped from all of them.
func TestR103pdReasoningEffortStillResolvedFromCompatibleNamespaces(t *testing.T) {
	body, err := r102clsdBody(t, map[string]interface{}{"openaiCompatible": map[string]interface{}{"reasoningEffort": "low", "user": "u", "textVerbosity": "high"}})
	if err != nil {
		t.Fatal(err)
	}
	if body["reasoning_effort"] != "low" {
		t.Errorf("reasoning_effort = %v, want low", body["reasoning_effort"])
	}
	for _, k := range []string{"user", "verbosity", "textVerbosity"} {
		if _, ok := body[k]; ok {
			t.Errorf("%s sent", k)
		}
	}

	body, err = r102clsdBody(t, map[string]interface{}{
		"openaiCompatible": map[string]interface{}{"reasoningEffort": "low"},
		"zai":              map[string]interface{}{"reasoningEffort": "max", "user": "u", "textVerbosity": "low", "doSample": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body["reasoning_effort"] != "max" || body["do_sample"] != false {
		t.Errorf("zai namespace did not win: %v", body)
	}
	for _, k := range []string{"user", "verbosity", "textVerbosity"} {
		if _, ok := body[k]; ok {
			t.Errorf("%s sent from the zai namespace", k)
		}
	}

	// A null effort in the openai-compatible namespace is an explicit null
	// (z.string().nullish()); the zai enum rejects it.
	body, err = r102clsdBody(t, map[string]interface{}{"openaiCompatible": map[string]interface{}{"reasoningEffort": nil}})
	if v, ok := body["reasoning_effort"]; err != nil || !ok || v != nil {
		t.Errorf("null effort: %v, %v, %v", v, ok, err)
	}
	if err = validateChatProviderOptions(map[string]interface{}{"zai": map[string]interface{}{"reasoningEffort": nil}}); err == nil {
		t.Error("zai.reasoningEffort null accepted")
	}
}
