package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func exFields() map[string]provider.ExtractionField {
	return map[string]provider.ExtractionField{"invoiceNumber": {Type: "text", Instructions: "Invoice number"}}
}

func intp(v int) *int { return &v }

func exModel() *testutil.MockExtractionModel {
	return &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
		return &provider.ExtractionResult{
			Answers:  map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041"}},
			Usage:    &provider.ExtractionUsage{InputTokens: intp(12), OutputTokens: intp(2)},
			Response: &provider.ExtractionResponseInfo{ID: "test-response-id", ModelID: "mock-model-resolved"},
		}, nil
	}}
}

func attrMap(s sdktrace.ReadOnlySpan) map[string]interface{} {
	out := map[string]interface{}{}
	for _, kv := range s.Attributes() {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}
	return out
}

func extractTelemetry(t *testing.T, opts telemetry.OpenTelemetryOptions, record *bool) (*telemetry.Options, func() []sdktrace.ReadOnlySpan) {
	t.Helper()
	rec, tracer := frTracer(t)
	opts.Tracer = tracer
	return &telemetry.Options{RecordInputs: record, Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(opts)}}, rec.Ended
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > creates extraction spans
func TestTSPortExtractCreatesSpans(t *testing.T) {
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{ExperimentalExtraction: true}, nil)
	_, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: exModel(), State: "Invoice INV-2041", Fields: exFields(), ReferenceDate: "2026-11-18", Telemetry: telemetry2(tel)})
	if err != nil {
		t.Fatal(err)
	}
	spans := ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	var root, child sdktrace.ReadOnlySpan
	for _, s := range spans {
		if s.Name() != "extract mock-model-id" {
			t.Errorf("span name = %q", s.Name())
		}
		if s.Parent().IsValid() {
			child = s
		} else {
			root = s
		}
	}
	if root == nil || child == nil {
		t.Fatal("expected one root and one nested span")
	}
	common := map[string]interface{}{
		"ai.extraction.referenceDate": "2026-11-18",
		"ai.extraction.answers":       `{"invoiceNumber":{"type":"text","value":"INV-2041"}}`,
		"gen_ai.operation.name":       "extract",
		"gen_ai.provider.name":        "mock-provider",
		"gen_ai.request.model":        "mock-model-id",
	}
	wantRoot := map[string]interface{}{"ai.extraction.state": `"Invoice INV-2041"`}
	wantChild := map[string]interface{}{
		"ai.extraction.state": `[{"type":"text","text":"Invoice INV-2041"}]`,
		"gen_ai.response.id":  "test-response-id", "gen_ai.response.model": "mock-model-resolved",
		"gen_ai.usage.input_tokens": int64(12), "gen_ai.usage.output_tokens": int64(2),
	}
	for name, tc := range map[string]struct {
		span sdktrace.ReadOnlySpan
		want map[string]interface{}
	}{"root": {root, wantRoot}, "model call": {child, wantChild}} {
		got := attrMap(tc.span)
		for k, v := range common {
			if got[k] != v {
				t.Errorf("%s: %s = %v, want %v", name, k, got[k], v)
			}
		}
		// The fields attribute is compared by value: Go records the keys sorted
		// (see TestTSPortExtractFieldsKeyOrderRed).
		sameJSONExternal(t, asString(got["ai.extraction.fields"]), `{"invoiceNumber":{"type":"text","instructions":"Invoice number"}}`)
		for k, v := range tc.want {
			if got[k] != v {
				t.Errorf("%s: %s = %v, want %v", name, k, got[k], v)
			}
		}
	}
}

func telemetry2(o *telemetry.Options) *ai.TelemetrySettings { return o }

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > omits extraction content unless experimental_extraction is enabled
func TestTSPortExtractOmitsContentByDefault(t *testing.T) {
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{}, nil)
	if _, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: exModel(), State: "Invoice INV-2041", Fields: exFields(), ReferenceDate: "2026-11-18", Telemetry: telemetry2(tel)}); err != nil {
		t.Fatal(err)
	}
	spans := ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	for _, s := range spans {
		for k := range attrMap(s) {
			if strings.HasPrefix(k, "ai.extraction.") {
				t.Errorf("span %q has %s", s.Name(), k)
			}
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > hides extraction inputs when recordInputs is false
func TestTSPortExtractHidesInputsWhenRecordInputsFalse(t *testing.T) {
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{ExperimentalExtraction: true}, telemetry.Bool(false))
	if _, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: exModel(), State: "Invoice INV-2041", Fields: exFields(), ReferenceDate: "2026-11-18", Telemetry: telemetry2(tel)}); err != nil {
		t.Fatal(err)
	}
	spans := ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	for _, s := range spans {
		got := attrMap(s)
		for _, k := range []string{"ai.extraction.state", "ai.extraction.fields", "ai.extraction.referenceDate"} {
			if _, ok := got[k]; ok {
				t.Errorf("span %q recorded %s with recordInputs=false", s.Name(), k)
			}
		}
		if got["ai.extraction.answers"] != `{"invoiceNumber":{"type":"text","value":"INV-2041"}}` {
			t.Errorf("answers = %v", got["ai.extraction.answers"])
		}
		for _, v := range got {
			if str, ok := v.(string); ok && strings.Contains(str, "Invoice INV-2041") {
				t.Errorf("input leaked: %s", str)
			}
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > keeps file urls and provider metadata out of extraction spans
func TestTSPortExtractKeepsFileURLsAndMetadataOut(t *testing.T) {
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{ExperimentalExtraction: true, ProviderMetadata: true}, nil)
	model := &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
		return &provider.ExtractionResult{
			Answers:          map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041"}},
			ProviderMetadata: map[string]interface{}{"scaledown": map[string]interface{}{"ocrText": "secret document text"}},
		}, nil
	}}
	download := func(_ context.Context, reqs []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
		out := make([]*promptutils.DownloadResult, len(reqs))
		for i := range reqs {
			out[i] = &promptutils.DownloadResult{Data: []byte{1, 2, 3}, MediaType: "application/pdf"}
		}
		return out, nil
	}
	state := []provider.DecisionStatePart{provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, URL: url})}
	if _, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: model, State: state, Fields: exFields(), ExperimentalDownload: download, Telemetry: telemetry2(tel)}); err != nil {
		t.Fatal(err)
	}
	spans := ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	var all string
	for _, s := range spans {
		for k, v := range attrMap(s) {
			all += k + "=" + asString(v) + "\n"
		}
		for _, e := range s.Events() {
			all += e.Name
			for _, kv := range e.Attributes {
				all += kv.Value.String()
			}
		}
	}
	if strings.Contains(all, "secret") {
		t.Errorf("secret leaked into the spans:\n%s", all)
	}
	var found bool
	for _, s := range spans {
		if attrMap(s)["ai.extraction.state"] == `[{"type":"file","mediaType":"application/pdf","data":"[redacted]"}]` {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no span has the redacted file state:\n%s", all)
	}
}

func asString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > keeps the url of a failed download out of extraction spans
func TestTSPortExtractFailedDownloadURLKeptOut(t *testing.T) {
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{}, nil)
	download := func(context.Context, []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
		return nil, providererrors.NewDownloadError(url, 0, "", "Download of "+url+" exceeded maximum size of 10 bytes.", nil)
	}
	state := []provider.DecisionStatePart{provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, URL: url})}
	_, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: &testutil.MockExtractionModel{}, State: state, Fields: exFields(), ExperimentalDownload: download, Telemetry: telemetry2(tel)})
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || de.URL != url {
		t.Fatalf("err = %v, want the download error with its url", err)
	}
	spans := ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(spans))
	}
	s := spans[0]
	if s.Status().Code != codes.Error {
		t.Errorf("status = %v", s.Status())
	}
	if strings.Contains(s.Status().Description, "secret") {
		t.Errorf("status leaks the url: %q", s.Status().Description)
	}
	for _, e := range s.Events() {
		for _, kv := range e.Attributes {
			if strings.Contains(kv.Value.String(), "secret") {
				t.Errorf("event %s leaks: %s", e.Name, kv.Value.String())
			}
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry integration with extract > ends both spans with error status when $name
func TestTSPortExtractEndsSpansWithErrorStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		do      func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error)
		message string
	}{
		"the model call fails": {func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			return nil, errors.New("extraction failed")
		}, "extraction failed"},
		"a field is refused": {func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "refusal"}}}, nil
		}, `Extraction model "mock-model-id" from provider "mock-provider" refused field "invoiceNumber".`},
	} {
		t.Run(name, func(t *testing.T) {
			tel, ended := extractTelemetry(t, telemetry.OpenTelemetryOptions{}, nil)
			_, err := ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{Model: &testutil.MockExtractionModel{DoExtractFunc: tc.do}, State: "Invoice INV-2041", Fields: exFields(), MaxRetries: intp(0), Telemetry: telemetry2(tel)})
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("err = %v, want %q", err, tc.message)
			}
			spans := ended()
			if len(spans) != 2 {
				t.Fatalf("spans = %d, want 2", len(spans))
			}
			for _, s := range spans {
				if s.Status().Code != codes.Error || !strings.Contains(s.Status().Description, tc.message) {
					t.Errorf("span %q status = %v", s.Name(), s.Status())
				}
				if n := len(s.Events()); n != 1 || s.Events()[0].Name != "exception" {
					t.Errorf("span %q events = %v, want one exception", s.Name(), s.Events())
				}
			}
		})
	}
}

func sameJSONExternal(t *testing.T, got, want string) {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Errorf("not JSON: %q", got)
		return
	}
	_ = json.Unmarshal([]byte(want), &w)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got %s want %s", got, want)
	}
}
