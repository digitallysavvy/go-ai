package ai

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func codexTelemetryMessages(t *testing.T, kinds ...telemetry.DiagnosticEventType) func() []telemetry.DiagnosticMessage {
	t.Helper()
	var mu sync.Mutex
	var messages []telemetry.DiagnosticMessage
	unsubscribe := telemetry.SubscribeDiagnostic(func(_ context.Context, message telemetry.DiagnosticMessage) error {
		for _, kind := range kinds {
			if message.Type == kind {
				mu.Lock()
				messages = append(messages, message)
				mu.Unlock()
				break
			}
		}
		return nil
	})
	t.Cleanup(unsubscribe)
	return func() []telemetry.DiagnosticMessage {
		mu.Lock()
		defer mu.Unlock()
		return append([]telemetry.DiagnosticMessage(nil), messages...)
	}
}

func codexTelemetryDecide(t *testing.T, settings *telemetry.Options, runtimeContext map[string]interface{}) {
	t.Helper()
	model := &mockDecisionModel{
		doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
			return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{
				"refund": {Type: "boolean", Probability: port2genP(0.9)},
			}}, nil
		},
	}
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: "Please refund me",
		Questions:             map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}},
		ExperimentalTelemetry: settings, RuntimeContext: runtimeContext,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func codexTelemetryExtractOptions() ExtractOptions {
	return ExtractOptions{
		Model: port2genExtractModelAnswers(map[string]provider.ExtractionAnswer{
			"invoiceNumber": {Type: "text", Value: "INV-2041"},
		}),
		State:  "Invoice INV-2041",
		Fields: map[string]provider.ExtractionField{"invoiceNumber": {Type: "text", Instructions: "Invoice number"}},
	}
}

func codexTelemetryExtractStart(t *testing.T, opts ExtractOptions) telemetry.ExtractStartEvent {
	t.Helper()
	messages := codexTelemetryMessages(t, telemetry.DiagnosticEventOnExtractStart)
	if _, err := ExperimentalExtract(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	recorded := messages()
	if len(recorded) != 1 {
		t.Fatalf("extract starts = %d, want 1", len(recorded))
	}
	return recorded[0].Event.(telemetry.ExtractStartEvent)
}

func codexTelemetryDecideStart(t *testing.T, settings *telemetry.Options, runtimeContext map[string]interface{}) telemetry.DecideStartEvent {
	t.Helper()
	messages := codexTelemetryMessages(t, telemetry.DiagnosticEventOnDecideStart)
	codexTelemetryDecide(t, settings, runtimeContext)
	recorded := messages()
	if len(recorded) != 1 {
		t.Fatalf("decide starts = %d, want 1", len(recorded))
	}
	return recorded[0].Event.(telemetry.DecideStartEvent)
}

var codexTelemetryExcludedSettings = []struct {
	name     string
	settings *telemetry.Options
}{
	{"omitted", nil},
	{"empty", &telemetry.Options{}},
	{"explicit", &telemetry.Options{IncludeRuntimeContext: map[string]bool{"secret": false}}},
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > excludes decide runtime context with $name
// (its directive is on TestTSPortNaportsDecideRuntimeContextExcludedWithoutAllowlist, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryDecideExcludesRuntimeContext(t *testing.T) {
	for _, tc := range codexTelemetryExcludedSettings {
		t.Run(tc.name, func(t *testing.T) {
			start := codexTelemetryDecideStart(t, tc.settings, map[string]interface{}{"secret": "hidden"})
			if len(start.RuntimeContext) != 0 {
				t.Fatal("decide runtime context should be empty")
			}
		})
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes only allowlisted decide runtime context in tracing
// (its directive is on TestTSPortNaportsDecideRuntimeContextAllowlistOnly, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryDecideAllowsRuntimeContext(t *testing.T) {
	start := codexTelemetryDecideStart(t, &telemetry.Options{IncludeRuntimeContext: map[string]bool{"requestId": true}}, map[string]interface{}{"requestId": "request-1", "secret": "hidden"})
	if !maps.Equal(start.RuntimeContext, map[string]interface{}{"requestId": "request-1"}) {
		t.Fatal("decide runtime context must contain only requestId")
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > excludes extract runtime context with $name
// (its directive is on TestTSPortNaportsExtractRuntimeContextExcludedWithoutAllowlist, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryExtractExcludesRuntimeContext(t *testing.T) {
	for _, tc := range codexTelemetryExcludedSettings {
		t.Run(tc.name, func(t *testing.T) {
			opts := codexTelemetryExtractOptions()
			opts.ExperimentalTelemetry = tc.settings
			opts.RuntimeContext = map[string]interface{}{"secret": "hidden"}
			start := codexTelemetryExtractStart(t, opts)
			if len(start.RuntimeContext) != 0 {
				t.Fatal("extract runtime context should be empty")
			}
		})
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes only allowlisted extract runtime context in tracing
// (its directive is on TestTSPortNaportsExtractRuntimeContextAllowlistOnly, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryExtractAllowsRuntimeContext(t *testing.T) {
	opts := codexTelemetryExtractOptions()
	opts.ExperimentalTelemetry = &telemetry.Options{IncludeRuntimeContext: map[string]bool{"requestId": true}}
	opts.RuntimeContext = map[string]interface{}{"requestId": "request-1", "secret": "hidden"}
	start := codexTelemetryExtractStart(t, opts)
	if !maps.Equal(start.RuntimeContext, map[string]interface{}{"requestId": "request-1"}) {
		t.Fatal("extract runtime context must contain only requestId")
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > keeps request headers and provider options out of extract tracing
// (its directive is on TestTSPortNaportsExtractHeadersAndProviderOptionsNotPublished, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryExtractOmitsRequestMetadata(t *testing.T) {
	opts := codexTelemetryExtractOptions()
	opts.Headers = map[string]string{"authorization": codexTelemetryFakeSecret("Bearer ", "secret-token")}
	opts.ProviderOptions = map[string]interface{}{"gateway": map[string]interface{}{
		"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": codexTelemetryFakeSecret("secret-", "key")}}},
	}}
	start := codexTelemetryExtractStart(t, opts)
	if start.Headers != nil || len(start.ProviderOptions) != 0 {
		t.Fatal("extract tracing must omit headers and have empty provider options")
	}
	codexTelemetryRequireNoSecret(t, start)
}

// Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func codexTelemetryFakeSecret(prefix, body string) string { return prefix + body }

func codexTelemetryRequireNoSecret(t *testing.T, value interface{}) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Fatal("published extract value contains the fixture secret")
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > redacts file urls and failed download urls from extract tracing
// (its directive is on TestTSPortNaportsExtractFileURLsAndFailedDownloadURLsNotPublished, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryExtractRedactsDownloadURL(t *testing.T) {
	url := codexTelemetryFakeSecret("https://files.example.com/invoice.pdf?X-Amz-Signature=", "secret")
	opts := codexTelemetryExtractOptions()
	opts.State = []provider.DecisionStatePart{
		provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}),
	}
	opts.ExperimentalDownload = func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
		return nil, &providererrors.DownloadError{URL: url, Message: "Download of " + url + " exceeded maximum size of 10 bytes."}
	}
	messages := codexTelemetryMessages(t, telemetry.DiagnosticEventOnExtractStart, telemetry.DiagnosticEventOnError)
	_, err := ExperimentalExtract(t.Context(), opts)
	var raw *providererrors.DownloadError
	if !errors.As(err, &raw) || raw.URL != url {
		t.Fatal("the caller must receive the unsanitized download error")
	}
	recorded := messages()
	if len(recorded) != 2 || recorded[0].Type != telemetry.DiagnosticEventOnExtractStart || recorded[1].Type != telemetry.DiagnosticEventOnError {
		t.Fatalf("published %d messages, want extract start and error", len(recorded))
	}
	codexTelemetryRequireNoSecret(t, recorded[0].Event)
	published := recorded[1].Event.(telemetry.TelemetryErrorEvent).Error
	codexTelemetryRequireNoSecret(t, published)
	if published == nil || strings.Contains(published.Error(), "secret") {
		t.Fatal("published error should omit the fixture secret")
	}
}

// Second port of the TS case packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > hides extraction inputs in tracing when inputs are not recorded
// (its directive is on TestTSPortNaportsExtractInputsHiddenWhenInputsNotRecorded, ts_port_naports_diag_decide_extract_test.go).
func TestTSPortCodexTelemetryExtractHidesInputs(t *testing.T) {
	opts := codexTelemetryExtractOptions()
	opts.ReferenceDate = "2026-11-18"
	opts.ExperimentalTelemetry = &telemetry.Options{RecordInputs: telemetry.Bool(false)}
	start := codexTelemetryExtractStart(t, opts)
	state, ok := start.State.(string)
	if !ok || state != "" {
		t.Fatalf("hidden state = %#v, want an empty string", start.State)
	}
	if start.ReferenceDate != "" || start.ReferenceDateSet {
		t.Fatal("reference date should be absent")
	}
	fields, ok := start.Fields.(map[string]interface{})
	if !ok || len(fields) != 0 {
		t.Fatalf("hidden fields = %#v, want empty fields", start.Fields)
	}
}
