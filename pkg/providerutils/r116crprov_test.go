package providerutils

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR116crprovResolveEmbeddingDimensionsFraction(t *testing.T) {
	top := 64
	for name, c := range map[string]struct {
		v    interface{}
		want interface{}
		ok   bool
	}{
		"fraction":    {7.5, 7.5, true},
		"fractionNum": {json.Number("7.5"), 7.5, true},
		"int":         {float64(512), 512, true},
		"absent":      {nil, 64, true},
		"nan":         {"x", 64, true},
	} {
		got, ok := ResolveEmbeddingDimensions(c.v, &top)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %v (%T), %v; want %v (%T)", name, got, got, ok, c.want, c.want)
		}
	}
	if _, ok := ResolveEmbeddingDimensions(nil, nil); ok {
		t.Error("nothing set must report ok=false")
	}
}

func TestR116crprovNormalizeOptionsJSONChecked(t *testing.T) {
	got, err := NormalizeOptionsJSONChecked(map[string]interface{}{"p": map[string]interface{}{"n": 3, "f": func() {}}})
	if err != nil || got["p"].(map[string]interface{})["n"] != float64(3) {
		t.Fatalf("plain options: %v %v", got, err)
	}
	if _, ok := got["p"].(map[string]interface{})["f"]; ok {
		t.Fatal("a func member must be omitted")
	}
	self := map[string]interface{}{}
	self["self"] = self
	if _, err := NormalizeOptionsJSONChecked(map[string]interface{}{"p": self}); err == nil {
		t.Fatal("a cycle must be an error")
	}
	if out, err := NormalizeOptionsJSONChecked(nil); out != nil || err != nil {
		t.Fatal("nil in, nil out")
	}
}

// Over the work budget the unchecked function returns its input (no error
// path); the checked one fails the call.
func TestR116crprovNormalizeOptionsJSONCheckedTooLarge(t *testing.T) {
	t.Cleanup(cycleguard.SetWorkLimitForTest(4096))
	below := map[string]interface{}{"leaf": "x"}
	for i := 0; i < 20; i++ {
		below = map[string]interface{}{"a": below, "b": below}
	}
	in := map[string]interface{}{"p": below}
	_, err := NormalizeOptionsJSONChecked(in)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want a too-large error", err)
	}
}

func TestR116crprovCheckMessageOptionsEncodable(t *testing.T) {
	self := map[string]interface{}{}
	self["self"] = self
	cyclic := map[string]interface{}{"openai": self}
	withFunc := map[string]interface{}{"openai": map[string]interface{}{"itemId": "x", "cb": func() {}}}
	for name, m := range map[string]types.Message{
		"message options":    {Role: types.RoleUser, ProviderOptions: cyclic},
		"text part":          {Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "a", ProviderOptions: cyclic}}},
		"text part pointer":  {Role: types.RoleAssistant, Content: []types.ContentPart{&types.TextContent{Text: "a", ProviderOptions: cyclic}}},
		"tool call metadata": {Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c", ToolName: "f", ProviderMetadata: cyclic}}},
		"tool call tool md":  {Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c", ToolName: "f", ToolMetadata: cyclic}}},
	} {
		if err := CheckMessageOptionsEncodable([]types.Message{m}); err == nil {
			t.Errorf("%s: want an error", name)
		}
		// CheckToolPartsEncodable runs it, so every converter that checks tool parts checks these
		if err := CheckToolPartsEncodable([]types.Message{m}); err == nil {
			t.Errorf("%s: CheckToolPartsEncodable must report it too", name)
		}
	}
	ok := types.Message{Role: types.RoleAssistant, ProviderOptions: withFunc,
		Content:   []types.ContentPart{types.TextContent{Text: "a", ProviderOptions: withFunc}},
		ToolCalls: []types.ToolCall{{ID: "c", ToolName: "f", ProviderMetadata: withFunc}}}
	if err := CheckMessageOptionsEncodable([]types.Message{ok}); err != nil {
		t.Errorf("a func member is omitted, not an error: %v", err)
	}
}
