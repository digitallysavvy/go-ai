package responses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 113 (revcore CR 1 / 2): the additionalTools provider OPTION and a
// provider tool's ProviderArgs (configuration, not a tool input) omit a func
// member like JS JSON.stringify instead of failing the call.
func TestR113integAdditionalToolsOmitFuncMember(t *testing.T) {
	type entry struct {
		Type       string                 `json:"type"`
		Name       string                 `json:"name"`
		Parameters map[string]interface{} `json:"parameters"`
		Hook       func()                 `json:"hook"`
	}
	plain := []interface{}{map[string]interface{}{"type": "function", "name": "x", "parameters": map[string]interface{}{}}}
	withFunc := []interface{}{entry{Type: "function", Name: "x", Parameters: map[string]interface{}{}, Hook: func() {}}}
	want, err := convertToolItems(additionalToolsResult(map[string]interface{}{"openai": map[string]interface{}{"additionalTools": plain}}))
	if err != nil {
		t.Fatalf("plain: %v", err)
	}
	got, err := convertToolItems(additionalToolsResult(map[string]interface{}{"openai": map[string]interface{}{"additionalTools": withFunc}}))
	if err != nil {
		t.Fatalf("entry with a func member: %v, want it omitted", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	// The reader itself (convertToolItems may receive options already cleaned).
	direct, err := parseAdditionalToolEntries(withFunc, "additionalTools")
	if err != nil || len(direct) != 1 {
		t.Fatalf("parseAdditionalToolEntries: %d entries, err %v; want the func member omitted", len(direct), err)
	}
}

func TestR113integProviderArgsOmitFuncMember(t *testing.T) {
	mk := func(args map[string]interface{}) types.Tool {
		return types.Tool{Name: "openai.mcp", Type: types.ToolTypeProviderDefined, ProviderID: "openai.mcp", ProviderArgs: args}
	}
	want, err := PrepareToolsWithError([]types.Tool{mk(map[string]interface{}{"serverLabel": "l", "serverUrl": "https://example.com/mcp"})})
	if err != nil {
		t.Fatalf("plain args: %v", err)
	}
	got, err := PrepareToolsWithError([]types.Tool{mk(map[string]interface{}{"serverLabel": "l", "serverUrl": "https://example.com/mcp", "onCall": func() {}})})
	if err != nil {
		t.Fatalf("args with a func member: %v, want it omitted", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
