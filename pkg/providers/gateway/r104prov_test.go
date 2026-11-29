package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A typed nil namespace is a TS undefined on the Live realtime path too: it
// is absent, not a null that fails validation or reaches the wire.
func TestR104provLiveTypedNilProviderOptionsAreAbsent(t *testing.T) {
	m := &RealtimeModelLive{provider: &Provider{}, modelID: "openai/gpt-live-1"}
	raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "context-append", Content: "c", ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"channel": "thinking"}, "gone": (*GatewayProviderOptions)(nil), "gone2": []string(nil),
	}})
	if err != nil {
		t.Fatalf("context-append: %v", err)
	}
	if strings.Contains(string(raw), "gone") || !strings.Contains(string(raw), `"channel":"thinking"`) {
		t.Fatalf("context-append = %s", raw)
	}
	out, err := m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{
		"openai": (*GatewayProviderOptions)(nil), "gateway": map[string]interface{}(nil),
	}}, provider.RealtimeSessionIntentConversation)
	if err != nil {
		t.Fatalf("session config: %v", err)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "null") {
		t.Fatalf("session config = %s", b)
	}
	// The non-Live realtime model passes the session config through.
	plain := (&RealtimeModel{}).BuildSessionConfig(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{"gone": (*GatewayProviderOptions)(nil), "k": 1}})
	b, _ = json.Marshal(plain)
	if strings.Contains(string(b), "gone") || !strings.Contains(string(b), `"k":1`) {
		t.Fatalf("session config = %s", b)
	}
}

// A typed nil nested inside a member is absent too, in every container the
// helper walks; an untyped nil stays a JS null and the caller's maps are not
// modified.
func TestR104provWireProviderOptionsPrunesNestedTypedNil(t *testing.T) {
	in := map[string]interface{}{
		"a": map[string]interface{}{"keep": 1, "gone": (*GatewayProviderOptions)(nil), "null": nil,
			"deep": []interface{}{map[string]interface{}{"gone": []string(nil), "k": "v"}, nil}},
	}
	out := gatewayWireProviderOptions(in)
	b, _ := json.Marshal(out)
	if got := string(b); got != `{"a":{"deep":[{"k":"v"},null],"keep":1,"null":null}}` {
		t.Fatalf("out = %s", got)
	}
	if _, ok := in["a"].(map[string]interface{})["gone"]; !ok {
		t.Fatal("the caller's map was modified")
	}
	clean := map[string]interface{}{"a": map[string]interface{}{"k": 1}}
	if got := gatewayWireProviderOptions(clean); got["a"] == nil {
		t.Fatal("clean options changed")
	}
}

func TestR104provToolProviderOptionsNestedTypedNil(t *testing.T) {
	po := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}, "gone": (*GatewayProviderOptions)(nil)}}
	body := r102clsbCapture(t, func(p *Provider) error {
		m, _ := p.LanguageModel("openai/gpt-4o")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}},
			Tools:  []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}},
		})
		return err
	})
	tools, _ := body["tools"].([]interface{})
	if len(tools) != 1 {
		t.Fatalf("body = %v", body)
	}
	b, _ := json.Marshal(tools[0])
	if strings.Contains(string(b), "gone") || strings.Contains(string(b), "null") || !strings.Contains(string(b), "ephemeral") {
		t.Fatalf("tool = %s", b)
	}
}

// TS conditionalModelFallbackSchema: `when` is required and the strict
// condition objects need a string question and an integer count; none of them
// may be silently coerced into a different condition.
func TestR104provModelFallbackStrictShapes(t *testing.T) {
	for _, in := range []string{
		`{"model":"a/b"}`,
		`{"model":"a/b","when":null}`,
		`{"model":"a/b","when":{"question":5,"confidenceBelow":0.5}}`,
		`{"model":"a/b","when":{"question":"q","probabilityBetween":[0.1,0.9]},"x":1}`,
		`{"model":"a/b","when":{"question":1,"probabilityBetween":[0.1,0.9]}}`,
		`{"model":"a/b","when":{"atLeast":{"count":1.5,"conditions":[{"confidenceBelow":0.5},{"confidenceBelow":0.6}]}}}`,
	} {
		var f GatewayModelFallback
		if err := json.Unmarshal([]byte(in), &f); err == nil {
			t.Errorf("%s accepted: %+v", in, f)
		}
	}
	// The unknown key is named.
	var f GatewayModelFallback
	err := json.Unmarshal([]byte(`{"model":"a/b","when":{"confidenceBelow":0.5,"foo":1}}`), &f)
	if err == nil || !strings.Contains(err.Error(), `"foo"`) {
		t.Errorf("err = %v, want the key named", err)
	}
	for _, in := range []string{
		`{"model":"a/b","when":{"confidenceBelow":0.5}}`,
		`{"model":"a/b","when":{"question":"q","confidenceBelow":0}}`,
		`{"model":"a/b","when":{"any":[{"confidenceBelow":0.5},{"all":[{"probabilityBetween":[0,1]}]}]}}`,
		`{"model":"a/b","when":{"atLeast":{"count":2,"conditions":[{"confidenceBelow":0.5},{"confidenceBelow":0.6}]}}}`,
	} {
		var f GatewayModelFallback
		if err := json.Unmarshal([]byte(in), &f); err != nil || f.When == nil {
			t.Errorf("%s: %+v, %v", in, f, err)
		}
	}
}

// The request-time check names an undeclared key in a condition.
func TestR104provConditionValidationNamesTheKey(t *testing.T) {
	err := validateGatewayDecisionProviderOptions(map[string]interface{}{"models": []interface{}{
		map[string]interface{}{"model": "a/b", "when": map[string]interface{}{"confidenceBelow": 0.5, "foo": 1.0}},
	}})
	if err == nil || !strings.Contains(r104provCause(err), `"foo"`) {
		t.Fatalf("err = %v", err)
	}
	err = validateGatewayDecisionProviderOptions(map[string]interface{}{"models": []interface{}{
		map[string]interface{}{"model": "a/b", "when": map[string]interface{}{"any": []interface{}{map[string]interface{}{"confidenceBelow": 0.5}}, "bar": 1.0}},
	}})
	if err == nil || !strings.Contains(r104provCause(err), `"bar"`) {
		t.Fatalf("err = %v", err)
	}
}

func r104provCause(err error) string {
	var parts []string
	for ; err != nil; err = errors.Unwrap(err) {
		parts = append(parts, err.Error())
	}
	return strings.Join(parts, ": ")
}
