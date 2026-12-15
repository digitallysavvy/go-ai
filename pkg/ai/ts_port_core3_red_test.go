//go:build tsportred

package ai

import "testing"

// Failing ports of stream-text.test.ts cases (finding, not fixed). Built only
// with -tags tsportred so the package stays green for everyone else.

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > provider-executed tools > provider-executed tool with preliminary result > should include the preliminary flag in the full stream
//
// RED: TS enriches a preliminary provider-executed result with the call's
// input and providerExecuted: true; Go forwards the preliminary result as
// the model sent it (stream.go skips enrichStreamedToolResultForModelOutput
// for Preliminary results), so both are missing on the first part.
func TestTSPortCore3_ProviderExecutedPreliminaryFullStream(t *testing.T) {
	_, parts := tsp3PreliminaryRun(t)
	var results []map[string]interface{}
	for _, p := range tsp3Parts(parts) {
		if p["type"] == "tool-result" {
			results = append(results, p)
		}
	}
	r87cstreambAssert(t, "tool-result parts", results, `[
		{"input":{},"output":{"result":"partial-image"},"preliminary":true,"providerExecuted":true,"toolCallId":"call-1","toolName":"image_generation","type":"tool-result"},
		{"input":{},"output":{"result":"final-image"},"providerExecuted":true,"toolCallId":"call-1","toolName":"image_generation","type":"tool-result"}]`)
}
