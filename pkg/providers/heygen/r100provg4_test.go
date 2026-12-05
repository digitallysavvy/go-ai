package heygen

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS 'warns about unsupported settings without adding fields to the request':
// the warnings are exactly {type, feature} (no details) and the request keys
// are exactly model, state, questions, in that order.
func TestR100provg4HeyGenDecisionWarningsAreExact(t *testing.T) {
	h := portprovgSetup(t, portprovgDecisionFixture, 200)
	opts := portprovgOptions()
	ten, low := 10, types.ReasoningLow
	opts.MaxOutputTokens, opts.Reasoning = &ten, &low
	opts.ProviderOptions = map[string]interface{}{"heygen": map[string]interface{}{"temperature": 0}}
	result, err := h.model.DoDecide(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Warning{
		{Type: "unsupported", Feature: "maxOutputTokens"},
		{Type: "unsupported", Feature: "reasoning"},
		{Type: "unsupported", Feature: "providerOptions.heygen.temperature"},
	}
	got, _ := json.Marshal(result.Warnings)
	wantJSON, _ := json.Marshal(want)
	if string(got) != string(wantJSON) {
		t.Fatalf("warnings = %s, want %s", got, wantJSON)
	}
	dec := json.NewDecoder(strings.NewReader(h.raw))
	var keys []string
	if tok, _ := dec.Token(); tok != json.Delim('{') {
		t.Fatalf("raw = %s", h.raw)
	}
	for dec.More() {
		k, _ := dec.Token()
		keys = append(keys, k.(string))
		var skip json.RawMessage
		_ = dec.Decode(&skip)
	}
	if len(keys) != 3 || keys[0] != "model" || keys[1] != "state" || keys[2] != "questions" {
		t.Fatalf("keys = %v", keys)
	}
}
