package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func codexRankDocuments() []string {
	return []string{"sunny day at the beach", "rainy day in the city", "cloudy day in the mountains"}
}

func codexRankResponse() types.RerankResponse {
	return types.RerankResponse{
		ID: "mock-response-id", ModelID: "mock-response-model-id",
		Headers: map[string][]string{"content-type": {"application/json"}}, Body: map[string]interface{}{"id": "123"},
	}
}

func codexRankModel(raw *types.RerankResult) *testutil.MockRerankingModel {
	return &testutil.MockRerankingModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) { return raw, nil }}
}

func codexRankMeta() map[string]interface{} {
	return map[string]interface{}{"aProvider": map[string]interface{}{"someResponseKey": "someResponseValue"}}
}

func codexRankFixture(withMetadata bool) *types.RerankResult {
	raw := &types.RerankResult{Ranking: []types.RerankItem{
		{Index: 2, RelevanceScore: 0.9}, {Index: 0, RelevanceScore: 0.8}, {Index: 1, RelevanceScore: 0.7},
	}, Response: codexRankResponse()}
	if withMetadata {
		raw.ProviderMetadata = codexRankMeta()
		raw.Warnings = []types.Warning{{Type: "other", Message: "test warning"}}
		raw.Response.Timestamp = time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	}
	return raw
}

func codexRankExpected(a, b, c interface{}) []RerankItem {
	return []RerankItem{{OriginalIndex: 2, Score: 0.9, Document: c}, {OriginalIndex: 0, Score: 0.8, Document: a}, {OriginalIndex: 1, Score: 0.7, Document: b}}
}

func codexRankSnapshotContext(value interface{}) interface{} {
	if fields, ok := value.(map[string]interface{}); ok && len(fields) == 0 {
		return nil
	}
	return value
}

func TestTSPortCodexMedia2RerankSnapshots(t *testing.T) {
	// Go generates the call ID internally and represents an unset context as
	// nil. Compare the snapshot fields with those representations accounted for.
	// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should send correct event information
	t.Run("Start", func(t *testing.T) {
		var got RerankStartEvent
		docs := codexRankDocuments()
		_, err := Rerank(t.Context(), RerankOptions{Model: codexRankModel(codexRankFixture(false)), Documents: docs, Query: "rainy day", TopN: intPtrT(3),
			Telemetry: &TelemetrySettings{FunctionID: "test-function"}, OnStart: func(event RerankStartEvent) { got = event }})
		if err != nil || got.CallID == "" {
			t.Fatalf("call ID = %q, error = %v", got.CallID, err)
		}
		got.RuntimeContext = codexRankSnapshotContext(got.RuntimeContext)
		want := RerankStartEvent{CallID: got.CallID, Documents: docs, MaxRetries: 2, ModelID: "mock-model-id",
			OperationID: "ai.rerank", Provider: "mock-provider", Query: "rainy day", TopN: intPtrT(3)}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("start = %#v, want %#v", got, want)
		}
	})
	// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should send correct event information
	t.Run("End", func(t *testing.T) {
		var got RerankEndEvent
		var startID string
		docs := codexRankDocuments()
		raw := codexRankFixture(true)
		result, err := Rerank(t.Context(), RerankOptions{Model: codexRankModel(raw), Documents: docs, Query: "rainy day", TopN: intPtrT(3),
			Telemetry: &TelemetrySettings{FunctionID: "test-function"},
			OnStart:   func(event RerankStartEvent) { startID = event.CallID },
			OnEnd:     func(event RerankEndEvent) { got = event }})
		if err != nil || startID == "" || got.CallID != startID {
			t.Fatalf("start ID = %q, end ID = %q, error = %v", startID, got.CallID, err)
		}
		got.RuntimeContext = codexRankSnapshotContext(got.RuntimeContext)
		want := RerankEndEvent{CallID: startID, Documents: docs, ModelID: "mock-model-id", OperationID: "ai.rerank", Provider: "mock-provider",
			ProviderMetadata: json.RawMessage(`{"aProvider":{"someResponseKey":"someResponseValue"}}`), Query: "rainy day",
			Ranking: codexRankExpected(docs[0], docs[1], docs[2]), Response: raw.Response,
			Warnings: []types.Warning{{Type: "other", Message: "test warning"}}, Result: result}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("end = %#v, want %#v", got, want)
		}
	})
}

// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > error handling > should reject invalid provider ranking index %s
func TestTSPortCodexMedia2RerankBadIndex(t *testing.T) {
	for _, index := range []int{3, -1, 5} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			items := []types.RerankItem{{Index: index, RelevanceScore: 0.9}}
			model := codexRankModel(nil)
			calls, endings := 0, 0
			model.DoRerankFunc = func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
				calls++
				return &types.RerankResult{Ranking: items}, nil
			}
			_, err := Rerank(t.Context(), RerankOptions{Model: model, Documents: []string{"a", "b", "c"}, Query: "q",
				OnEnd: func(RerankOnFinishEvent) { endings++ }})
			var invalid *providererrors.InvalidResponseDataError
			want := fmt.Sprintf("Invalid ranking index %d. Expected an integer between 0 and 2.", index)
			if !errors.As(err, &invalid) || err.Error() != want || !reflect.DeepEqual(invalid.Data, items) || calls != 1 || endings != 0 {
				t.Fatalf("error = %#v, calls = %d, end callbacks = %d", err, calls, endings)
			}
		})
	}
}

func TestTSPortCodexMedia2RerankResults(t *testing.T) {
	text := codexRankDocuments()
	objects := []map[string]interface{}{
		{"id": "123", "name": text[0]}, {"id": "456", "name": text[1]}, {"id": "789", "name": text[2]},
	}
	for _, tc := range []struct {
		name, check string
		object      bool
	}{
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should call the model with the correct options
		{"TextOptions", "options", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should return the correct original documents
		{"TextOriginal", "original", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should return the correct reranked documents
		{"TextOrder", "order", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should return the correct ranking
		{"TextRanking", "ranking", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should return the correct provider metadata
		{"TextMetadata", "metadata", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with string documents > should return the correct response
		{"TextResponse", "response", false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should call the model with the correct options
		{"ObjectOptions", "options", true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should return the correct original documents
		{"ObjectOriginal", "original", true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should return the correct reranked documents
		{"ObjectOrder", "order", true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should return the correct ranking
		{"ObjectRanking", "ranking", true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should return the correct provider metadata
		{"ObjectMetadata", "metadata", true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > rerank with object documents > should return the correct response
		{"ObjectResponse", "response", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var docs interface{} = text
			a, b, c := interface{}(text[0]), interface{}(text[1]), interface{}(text[2])
			if tc.object {
				docs = objects
				a, b, c = objects[0], objects[1], objects[2]
			}
			old := timeNow
			fixed := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
			timeNow = func() time.Time { return fixed }
			t.Cleanup(func() { timeNow = old })
			raw := codexRankFixture(false)
			raw.ProviderMetadata = codexRankMeta()
			model := codexRankModel(raw)
			var calls []*provider.RerankOptions
			model.DoRerankFunc = func(_ context.Context, opts *provider.RerankOptions) (*types.RerankResult, error) {
				calls = append(calls, opts)
				return raw, nil
			}
			options := map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}
			r, err := Rerank(t.Context(), RerankOptions{Model: model, Documents: docs, Query: "rainy day", TopN: intPtrT(3), ProviderOptions: options})
			if err != nil {
				t.Fatal(err)
			}
			response := codexRankResponse()
			response.Timestamp = fixed
			var got, want interface{}
			switch tc.check {
			case "options":
				got, want = calls, []*provider.RerankOptions{{Documents: docs, Query: "rainy day", TopN: intPtrT(3), ProviderOptions: options}}
			case "original":
				got, want = r.OriginalDocuments, docs
			case "order":
				got, want = r.RerankedDocuments, []interface{}{c, a, b}
			case "ranking":
				got, want = r.Ranking, codexRankExpected(a, b, c)
			case "metadata":
				got, want = r.ProviderMetadata, codexRankMeta()
			case "response":
				got, want = r.Response, response
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestTSPortCodexMedia2RerankEventFields(t *testing.T) {
	for _, tc := range []struct {
		name           string
		checks         func(*testing.T, RerankStartEvent, RerankEndEvent)
		telemetryAlias bool
	}{
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should include telemetry fields
		{"Telemetry", codexRankAssertNoTelemetry, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should accept deprecated experimental_telemetry as an alias for telemetry
		{"TelemetryAlias", codexRankAssertNoTelemetry, true},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should include model information
		{"StartModel", func(t *testing.T, s RerankStartEvent, _ RerankEndEvent) {
			if s.Provider != "mock-provider" || s.ModelID != "mock-model-id" || s.OperationID != "ai.rerank" {
				t.Fatalf("start = %#v", s)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should include providerOptions, headers, documents, and query
		{"StartRequest", func(t *testing.T, s RerankStartEvent, _ RerankEndEvent) {
			if !reflect.DeepEqual(s.Headers, map[string]string{"x-custom": "header-value"}) ||
				!reflect.DeepEqual(s.ProviderOptions, map[string]interface{}{"myProvider": map[string]interface{}{"key": "value"}}) ||
				!reflect.DeepEqual(s.Documents, codexRankDocuments()) || s.Query != "rainy day" || s.TopN == nil || *s.TopN != 2 {
				t.Fatalf("start = %#v", s)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should include ranking and documents in event
		{"EndRanking", func(t *testing.T, _ RerankStartEvent, e RerankEndEvent) {
			d := codexRankDocuments()
			if !reflect.DeepEqual(e.Documents, d) || e.Query != "rainy day" || !reflect.DeepEqual(e.Ranking, codexRankExpected(d[0], d[1], d[2])) {
				t.Fatalf("end = %#v", e)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should include model information
		{"EndModel", func(t *testing.T, _ RerankStartEvent, e RerankEndEvent) {
			if e.Provider != "mock-provider" || e.ModelID != "mock-model-id" || e.OperationID != "ai.rerank" {
				t.Fatalf("end = %#v", e)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should include warnings and providerMetadata
		{"EndWarnings", func(t *testing.T, _ RerankStartEvent, e RerankEndEvent) {
			var meta map[string]interface{}
			if err := json.Unmarshal(e.ProviderMetadata, &meta); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(e.Warnings, []types.Warning{{Type: "other", Message: "test warning"}}) || !reflect.DeepEqual(meta, codexRankMeta()) {
				t.Fatalf("end = %#v", e)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should include response data
		{"EndResponse", func(t *testing.T, _ RerankStartEvent, e RerankEndEvent) {
			want := codexRankResponse()
			want.Timestamp = time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
			if !reflect.DeepEqual(e.Response, want) {
				t.Fatalf("response = %#v, want %#v", e.Response, want)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart and onEnd together > should have consistent callId across both events
		{"CorrelatedID", func(t *testing.T, s RerankStartEvent, e RerankEndEvent) {
			if s.CallID == "" || s.CallID != e.CallID {
				t.Fatalf("call IDs = %q, %q", s.CallID, e.CallID)
			}
		}, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart and onEnd together > should fire callbacks for empty documents
		{"EmptyDocuments", func(t *testing.T, s RerankStartEvent, e RerankEndEvent) {
			if s.CallID == "" || s.CallID != e.CallID || !reflect.DeepEqual(s.Documents, []string{}) ||
				!reflect.DeepEqual(e.Documents, []string{}) || !reflect.DeepEqual(e.Ranking, []RerankItem{}) {
				t.Fatalf("start = %#v, end = %#v", s, e)
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s RerankStartEvent
			var e RerankEndEvent
			r := codexRankFixture(tc.name == "EndWarnings" || tc.name == "EndResponse" || tc.name == "EndRanking" || tc.name == "EndModel")
			opts := RerankOptions{Model: codexRankModel(r),
				Documents: codexRankDocuments(), Query: "rainy day",
				OnStart: func(ev RerankStartEvent) { s = ev },
				OnEnd:   func(ev RerankEndEvent) { e = ev }}
			switch tc.name {
			case "Telemetry", "TelemetryAlias":
				settings := &TelemetrySettings{IsEnabled: new(bool), RecordInputs: new(bool), RecordOutputs: new(bool), FunctionID: "rerank-fn"}
				*settings.IsEnabled, *settings.RecordOutputs = true, true
				if tc.telemetryAlias {
					settings.FunctionID = "rerank-fn-deprecated"
					opts.ExperimentalTelemetry = settings
				} else {
					opts.Telemetry = settings
				}
			case "StartRequest":
				opts.TopN, opts.Headers = intPtrT(2), map[string]string{"x-custom": "header-value"}
				opts.ProviderOptions = map[string]interface{}{"myProvider": map[string]interface{}{"key": "value"}}
			case "EmptyDocuments":
				opts.Documents = []string{}
			}
			if _, err := Rerank(t.Context(), opts); err != nil {
				t.Fatal(err)
			}
			tc.checks(t, s, e)
		})
	}
}

func codexRankAssertNoTelemetry(t *testing.T, event RerankStartEvent, _ RerankEndEvent) {
	t.Helper()
	if event.CallID == "" {
		t.Fatal("start callback did not run")
	}
	typ := reflect.TypeOf(event)
	for _, name := range []string{"IsEnabled", "RecordInputs", "RecordOutputs", "FunctionID"} {
		if _, exists := typ.FieldByName(name); exists {
			t.Fatalf("callback event contains %s", name)
		}
	}
}

func TestTSPortCodexMedia2RerankCallbackOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should be called before doRerank
		{"StartBefore", []string{"onStart", "doRerank"}},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should be called after doRerank
		{"EndAfter", []string{"doRerank", "onEnd"}},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart and onEnd together > should call onStart before doRerank and onEnd after
		{"Both", []string{"onStart", "doRerank", "onEnd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var order []string
			model := codexRankModel(nil)
			model.DoRerankFunc = func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
				order = append(order, "doRerank")
				return &types.RerankResult{Ranking: []types.RerankItem{{Index: 0, RelevanceScore: 0.9}}}, nil
			}
			opts := RerankOptions{Model: model, Documents: []string{"test document"}, Query: "test query"}
			if tc.name != "EndAfter" {
				opts.OnStart = func(RerankStartEvent) { order = append(order, "onStart") }
			}
			if tc.name != "StartBefore" {
				opts.OnEnd = func(RerankEndEvent) { order = append(order, "onEnd") }
			}
			if _, err := Rerank(t.Context(), opts); err != nil || !reflect.DeepEqual(order, tc.want) {
				t.Fatalf("order = %v, want %v, error = %v", order, tc.want, err)
			}
		})
	}
}

func TestTSPortCodexMedia2RerankCallbackFault(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		startFault, endFault, checkEnd bool
	}{
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart > should not break reranking when callback throws
		{"StartThrows", true, false, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should not break reranking when callback throws
		{"EndThrows", false, true, false},
		// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onStart and onEnd together > should still call onEnd when onStart throws
		{"StartThrowsWithEnd", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := RerankOptions{Model: codexRankModel(codexRankFixture(tc.endFault)), Documents: codexRankDocuments(), Query: "rainy day"}
			endCalled := false
			if tc.startFault {
				opts.OnStart = func(RerankStartEvent) {
					if tc.checkEnd {
						panic(errors.New("onStart error"))
					}
					panic(errors.New("callback error"))
				}
			}
			if tc.endFault {
				opts.OnEnd = func(RerankEndEvent) { panic(errors.New("callback error")) }
			}
			if tc.checkEnd {
				opts.OnEnd = func(RerankEndEvent) { endCalled = true }
			}
			r, err := Rerank(t.Context(), opts)
			if err != nil || len(r.Ranking) != 3 || (!tc.checkEnd && r.Ranking[0].Score != 0.9) || (tc.checkEnd && !endCalled) {
				t.Fatalf("result = %#v, end called = %t, error = %v", r, endCalled, err)
			}
		})
	}
}

// TS: packages/ai/src/rerank/rerank.test.ts :: rerank > options.onEnd > should isolate the result from ranking mutations in onEnd
func TestTSPortCodexMedia2RerankIsolatesRanking(t *testing.T) {
	docs := codexRankDocuments()
	r, err := Rerank(t.Context(), RerankOptions{Model: codexRankModel(codexRankFixture(true)), Documents: docs, Query: "rainy day",
		OnEnd: func(event RerankEndEvent) {
			event.Ranking[0].Document = "mutated document"
			changed := append(event.Ranking, RerankItem{Document: "appended document"})
			if len(changed) != 4 {
				t.Error("failed to append a fourth ranking item")
			}
		},
	})
	if err != nil || !reflect.DeepEqual(r.Ranking, codexRankExpected(docs[0], docs[1], docs[2])) ||
		!reflect.DeepEqual(r.RerankedDocuments, []interface{}{docs[2], docs[0], docs[1]}) {
		t.Fatalf("result = %#v, error = %v", r, err)
	}
}
