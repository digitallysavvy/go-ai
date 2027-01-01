//go:build tsportred

package ai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexMedia2RerankREDSnapshots(t *testing.T) {
	// Go does not expose the TypeScript call-ID generator seam; check that an ID is present.
	// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should send correct event information
	t.Run("Start", func(t *testing.T) {
		var got RerankStartEvent
		docs := codexRankDocuments()
		_, err := Rerank(t.Context(), RerankOptions{Model: codexRankModel(codexRankFixture(false)), Documents: docs, Query: "rainy day", TopN: intPtrT(3),
			Telemetry: &TelemetrySettings{FunctionID: "test-function"}, OnStart: func(e RerankStartEvent) { got = e }})
		if err != nil || got.CallID == "" {
			t.Fatalf("call ID = %q, error = %v", got.CallID, err)
		}
		want := RerankStartEvent{CallID: got.CallID, Documents: docs, MaxRetries: 2, ModelID: "mock-model-id",
			OperationID: "ai.rerank", Provider: "mock-provider", Query: "rainy day", RuntimeContext: map[string]interface{}{}, TopN: intPtrT(3)}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("start = %#v, want %#v", got, want)
		}
	})
	// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should send correct event information
	t.Run("End", func(t *testing.T) {
		var got RerankEndEvent
		docs := codexRankDocuments()
		raw := codexRankFixture(true)
		_, err := Rerank(t.Context(), RerankOptions{Model: codexRankModel(raw), Documents: docs, Query: "rainy day", TopN: intPtrT(3),
			Telemetry: &TelemetrySettings{FunctionID: "test-function"}, OnEnd: func(e RerankEndEvent) { got = e }})
		if err != nil || got.CallID == "" {
			t.Fatalf("call ID = %q, error = %v", got.CallID, err)
		}
		want := RerankEndEvent{CallID: got.CallID, Documents: docs, ModelID: "mock-model-id", OperationID: "ai.rerank", Provider: "mock-provider",
			ProviderMetadata: json.RawMessage(`{"aProvider":{"someResponseKey":"someResponseValue"}}`), Query: "rainy day",
			Ranking: codexRankExpected(docs[0], docs[1], docs[2]), Response: raw.Response, RuntimeContext: map[string]interface{}{},
			Warnings: []types.Warning{{Type: "other", Message: "test warning"}}, Result: got.Result}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("end = %#v, want %#v", got, want)
		}
	})
}
