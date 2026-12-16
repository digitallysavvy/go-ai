package tools

import "testing"

// Ported from packages/gateway/src/tool/gateway-tool-error.test.ts. TS
// validates the value against asSchema(gatewayTools[name]().outputSchema) and
// also asserts the parsed value equals the input (additive fields kept); the Go
// validator reports only accept / reject, so that second assertion is not made.

// TS: packages/gateway/src/tool/gateway-tool-error.test.ts :: Gateway tool errors > %s preserves structured errors and additive fields
func TestTSPortGatewayToolErrorsPreserveStructuredErrors(t *testing.T) {
	const value = `{"error":"gateway_rate_limit","message":"Retry later","statusCode":429,"retryAfter":"60","statusText":"Too Many Requests","future_field":true}`
	schemas := map[string]interface{}{
		"deepseekFetch":  NewDeepSeekFetch(DeepSeekFetchConfig{}).ToTool().OutputSchema,
		"deepseekSearch": NewDeepSeekSearch(DeepSeekSearchConfig{}).ToTool().OutputSchema,
		"parallelSearch": NewParallelSearch(ParallelSearchConfig{}).ToTool().OutputSchema,
		"takoSearch":     NewTakoSearch(TakoSearchConfig{}).ToTool().OutputSchema,
	}
	for name, s := range schemas {
		t.Run(name, func(t *testing.T) {
			if err := validateParallel(t, s, value); err != nil {
				t.Fatalf("structured error rejected: %v", err)
			}
		})
	}
}
