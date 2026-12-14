package aibridge

import "github.com/digitallysavvy/go-ai/pkg/provider/types"

// IsClientToolCall reports whether the client must answer the call, including
// with an error when the tool is missing or the input is invalid.
// The call flag follows generate-text.ts:1643–1646 at cb13b44329.
// Some providers omit it on deferred calls from non-executable definitions.
func IsClientToolCall(call types.ToolCall, tool *types.Tool) bool {
	if call.ProviderExecuted {
		return false
	}
	return call.ProviderExecutedSet || tool == nil || !tool.ProviderExecuted ||
		!tool.SupportsDeferredResults || tool.Execute != nil
}
