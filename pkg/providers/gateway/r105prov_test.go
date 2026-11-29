package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A self-referencing option value is left for the request encoder to report
// as an error; walking it must not recurse until the stack overflows (a fatal
// error, not a panic). Shared, non-cyclic values are still pruned in every
// place they appear.
func TestR105provWireProviderOptionsCycleIsNotWalkedForever(t *testing.T) {
	m := map[string]interface{}{"gone": (*GatewayProviderOptions)(nil)}
	m["self"] = m
	l := []interface{}{nil}
	l[0] = l
	viaList := map[string]interface{}{}
	viaList["list"] = []interface{}{viaList}
	for name, po := range map[string]map[string]interface{}{
		"map":   {"gateway": m},
		"list":  {"gateway": map[string]interface{}{"l": l}},
		"mixed": {"gateway": viaList},
	} {
		out := gatewayWireProviderOptions(po)
		if _, err := json.Marshal(out); err == nil {
			t.Errorf("%s: a cyclic value encoded without an error", name)
		}
	}
	shared := map[string]interface{}{"gone": []string(nil), "k": 1}
	out := gatewayWireProviderOptions(map[string]interface{}{"a": shared, "b": []interface{}{shared, shared}})
	b, _ := json.Marshal(out)
	if string(b) != `{"a":{"k":1},"b":[{"k":1},{"k":1}]}` {
		t.Fatalf("shared values: %s", b)
	}
}

func TestR105provCyclicProviderOptionsAreAnErrorOnTheRequestPath(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	var callErr error
	r102clsbCapture(t, func(p *Provider) error {
		m, _ := p.LanguageModel("openai/gpt-4o")
		_, callErr = m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"gateway": cyc},
		})
		return callErr
	})
	if callErr == nil {
		t.Fatal("a cyclic provider option was sent")
	}
}

// Non-nil typed values keep their encoding through the pruning: structs,
// json.RawMessage, []byte, an explicit null and key order.
func TestR105provWireProviderOptionsKeepsTypedValues(t *testing.T) {
	type payload struct {
		N *int   `json:"n"`
		S string `json:"s"`
	}
	in := map[string]interface{}{
		"z": map[string]interface{}{
			"raw":   json.RawMessage(`{"a":[1,2]}`),
			"bytes": []byte("hi"),
			"st":    payload{S: "x"},
			"ptr":   &payload{S: "y"},
			"null":  nil,
			"list":  []interface{}{nil, json.RawMessage(`1`), []byte("a"), (*payload)(nil)},
			"gone":  (*payload)(nil),
		},
		"a": []string{"p", "q"},
	}
	b, err := json.Marshal(gatewayWireProviderOptions(in))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":["p","q"],"z":{"bytes":"aGk=","list":[null,1,"YQ==",null],"null":null,"ptr":{"n":null,"s":"y"},"raw":{"a":[1,2]},"st":{"n":null,"s":"x"}}}`
	if strings.TrimSpace(string(b)) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

// A missing or null `when` is named in the error (not reported as a
// malformed condition), and an integer-valued float count is an integer for
// zod's .int().
func TestR105provModelFallbackWhenAndIntegerCount(t *testing.T) {
	for _, in := range []string{`{"model":"a/b"}`, `{"model":"a/b","when":null}`} {
		var f GatewayModelFallback
		err := json.Unmarshal([]byte(in), &f)
		if err == nil || !strings.Contains(err.Error(), "when is required") {
			t.Errorf("%s: err = %v", in, err)
		}
	}
	var f GatewayModelFallback
	in := `{"model":"a/b","when":{"atLeast":{"count":2.0,"conditions":[{"confidenceBelow":0.5},{"question":"q","probabilityBetween":[0,1]}]}}}`
	if err := json.Unmarshal([]byte(in), &f); err != nil || f.When == nil || f.When.AtLeast == nil || f.When.AtLeast.Count != 2 {
		t.Fatalf("%s: %+v, %v", in, f, err)
	}
	if err := validateGatewayDecisionProviderOptions(map[string]interface{}{"models": []interface{}{
		map[string]interface{}{"model": "a/b", "when": map[string]interface{}{"atLeast": map[string]interface{}{"count": 2.0, "conditions": []interface{}{
			map[string]interface{}{"confidenceBelow": 0.5}, map[string]interface{}{"question": "q", "probabilityBetween": []interface{}{0.0, 1.0}}}}}},
		"c/d",
	}}); err != nil {
		t.Fatalf("valid TS shape rejected: %v", err)
	}
}
