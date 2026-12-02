package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 113 (revcore CR 2): a provider tool's ProviderArgs are configuration;
// a func member is omitted like JS JSON.stringify, the other args still apply.
func TestR113integProviderArgsOmitFuncMember(t *testing.T) {
	mk := func(args map[string]interface{}) types.Tool {
		return types.Tool{Name: "anthropic.web_search_20260318", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20260318", ProviderArgs: args}
	}
	want := prepareTools(prepareToolsOptions{tools: []types.Tool{mk(map[string]interface{}{"maxUses": 3})}})
	if want.err != nil {
		t.Fatalf("plain args: %v", want.err)
	}
	got := prepareTools(prepareToolsOptions{tools: []types.Tool{mk(map[string]interface{}{"maxUses": 3, "onCall": func() {}})}})
	if got.err != nil {
		t.Fatalf("args with a func member: %v, want it omitted", got.err)
	}
	if !reflect.DeepEqual(got.tools, want.tools) {
		t.Fatalf("got %#v, want %#v", got.tools, want.tools)
	}
}
