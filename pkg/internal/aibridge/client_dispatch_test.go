package aibridge

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestIsClientToolCall(t *testing.T) {
	// Definition cases combine both flags and executor presence. Only the
	// provider/deferred definition without an executor can claim an omitted flag.
	for _, call := range []struct {
		name  string
		flags types.ToolCall
	}{
		{"omitted", types.ToolCall{}},
		{"explicit false", types.ToolCall{ProviderExecutedSet: true}},
		{"explicit true", types.ToolCall{ProviderExecuted: true, ProviderExecutedSet: true}},
		{"true without set bit", types.ToolCall{ProviderExecuted: true}},
	} {
		t.Run(call.name, func(t *testing.T) {
			if got := IsClientToolCall(call.flags, nil); got != !call.flags.ProviderExecuted {
				t.Errorf("missing tool classified as client=%v", got)
			}
			for _, provider := range []bool{false, true} {
				for _, deferred := range []bool{false, true} {
					for _, executes := range []bool{false, true} {
						t.Run(fmt.Sprintf("provider=%t/deferred=%t/executor=%t", provider, deferred, executes), func(t *testing.T) {
							tool := types.Tool{ProviderExecuted: provider, SupportsDeferredResults: deferred}
							if executes {
								tool.Execute = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
									t.Fatal("classification invoked an executor")
									return nil, nil
								}
							}
							want := true
							switch call.name {
							case "omitted":
								want = !provider || !deferred || executes
							case "explicit true", "true without set bit":
								want = false
							}
							if got := IsClientToolCall(call.flags, &tool); got != want {
								t.Errorf("IsClientToolCall = %v, want %v", got, want)
							}
						})
					}
				}
			}
		})
	}
}
