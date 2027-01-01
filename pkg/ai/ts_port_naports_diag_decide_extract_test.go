package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Go twins of TS packages/ai/src/telemetry/tracing-channel.test.ts: what a
// subscriber of the diagnostic channel can see from decide and extract.

func naportsDecideModel() *mockDecisionModel {
	prob := 0.9
	return &mockDecisionModel{
		providerName: "p", modelID: "m",
		doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
			return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"refund": {Type: "boolean", Probability: &prob}}}, nil
		},
	}
}

func naportsDecideQuestions() map[string]provider.DecisionQuestion {
	return map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?"}}
}

func naportsExtractModel() *testutil.MockExtractionModel {
	return &testutil.MockExtractionModel{
		DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041"}}}, nil
		},
	}
}

func naportsExtractFields() map[string]provider.ExtractionField {
	return map[string]provider.ExtractionField{"invoiceNumber": {Type: "text", Instructions: "Invoice number"}}
}

// naportsRuntimeContextOf returns the RuntimeContext map of every published
// message of the given type; it fails when a message has none.
func naportsRuntimeContextOf(t *testing.T, msgs []naportsPublished) []map[string]interface{} {
	t.Helper()
	var out []map[string]interface{}
	for _, m := range msgs {
		f, ok := naportsField(m.Event, "RuntimeContext")
		if !ok {
			t.Fatalf("%s event %T has no RuntimeContext field", m.Type, m.Event)
		}
		rc, _ := f.Interface().(map[string]interface{})
		out = append(out, rc)
	}
	return out
}

func naportsRuntimeCase(t *testing.T, kind string, include map[string]bool, telemetryNil bool, want map[string]interface{}) {
	t.Helper()
	snapshot := naportsSubscribe(t)
	var tel *telemetry.Options
	if !telemetryNil {
		tel = &telemetry.Options{IncludeRuntimeContext: include}
	}
	rc := map[string]interface{}{"secret": "hidden"}
	if want != nil && len(want) > 0 {
		rc = map[string]interface{}{"requestId": "request-1", "secret": "hidden"}
	}
	var startType telemetry.DiagnosticEventType
	if kind == "decide" {
		startType = telemetry.DiagnosticEventOnDecideStart
		if _, err := ExperimentalDecide(context.Background(), DecideOptions{
			Model: naportsDecideModel(), State: "Please refund me", Questions: naportsDecideQuestions(),
			ExperimentalTelemetry: tel, RuntimeContext: rc,
		}); err != nil {
			t.Fatal(err)
		}
	} else {
		startType = telemetry.DiagnosticEventOnExtractStart
		if _, err := ExperimentalExtract(context.Background(), ExtractOptions{
			Model: naportsExtractModel(), State: "Invoice INV-2041", Fields: naportsExtractFields(),
			ExperimentalTelemetry: tel, RuntimeContext: rc,
		}); err != nil {
			t.Fatal(err)
		}
	}
	all := snapshot()
	starts := naportsOfType(all, startType)
	if len(starts) != 1 {
		t.Fatalf("published %s messages = %d, want 1 (all types %v)", startType, len(starts), naportsTypes(all))
	}
	got := naportsRuntimeContextOf(t, starts)[0]
	if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Fatalf("%s runtime context = %#v, want %#v", kind, got, want)
	}
	// Every message the call published, not only the start event: the value
	// the caller kept out of the allowlist is nowhere in any of them.
	for _, m := range all {
		if strings.Contains(m.Walked, "hidden") {
			t.Fatalf("%s message holds the non-allowlisted runtime value:\n%s", m.Type, m.Walked)
		}
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > excludes decide runtime context with $name
func TestTSPortNaportsDecideRuntimeContextExcludedWithoutAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name         string
		telemetryNil bool
		include      map[string]bool
	}{
		{"an omitted allowlist", true, nil},
		{"an empty allowlist", false, nil},
		{"an explicitly excluded field", false, map[string]bool{"secret": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			naportsRuntimeCase(t, "decide", tc.include, tc.telemetryNil, map[string]interface{}{})
		})
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > excludes extract runtime context with $name
func TestTSPortNaportsExtractRuntimeContextExcludedWithoutAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name         string
		telemetryNil bool
		include      map[string]bool
	}{
		{"an omitted allowlist", true, nil},
		{"an empty allowlist", false, nil},
		{"an explicitly excluded field", false, map[string]bool{"secret": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			naportsRuntimeCase(t, "extract", tc.include, tc.telemetryNil, map[string]interface{}{})
		})
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes only allowlisted decide runtime context in tracing
func TestTSPortNaportsDecideRuntimeContextAllowlistOnly(t *testing.T) {
	naportsRuntimeCase(t, "decide", map[string]bool{"requestId": true}, false, map[string]interface{}{"requestId": "request-1"})
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes only allowlisted extract runtime context in tracing
func TestTSPortNaportsExtractRuntimeContextAllowlistOnly(t *testing.T) {
	naportsRuntimeCase(t, "extract", map[string]bool{"requestId": true}, false, map[string]interface{}{"requestId": "request-1"})
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > keeps request headers and provider options out of extract tracing
func TestTSPortNaportsExtractHeadersAndProviderOptionsNotPublished(t *testing.T) {
	snapshot := naportsSubscribe(t)
	if _, err := ExperimentalExtract(context.Background(), ExtractOptions{
		Model: naportsExtractModel(), State: "Invoice INV-2041", Fields: naportsExtractFields(),
		Headers: map[string]string{"authorization": "Bearer secret-token"},
		ProviderOptions: map[string]interface{}{
			"gateway": map[string]interface{}{"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": "secret-key"}}}},
		},
		ExperimentalTelemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true)},
	}); err != nil {
		t.Fatal(err)
	}
	all := snapshot()
	extractMsgs := naportsOfType(all, telemetry.DiagnosticEventOnExtractStart, telemetry.DiagnosticEventOnExtractEnd,
		telemetry.DiagnosticEventOnExtractionModelCallStart, telemetry.DiagnosticEventOnExtractionModelCallEnd)
	if len(extractMsgs) == 0 {
		t.Fatalf("no extract message published (types %v)", naportsTypes(all))
	}
	start := naportsOfType(all, telemetry.DiagnosticEventOnExtractStart)
	if len(start) != 1 {
		t.Fatalf("start messages = %d", len(start))
	}
	po, _ := naportsField(start[0].Event, "ProviderOptions")
	if po.Len() != 0 {
		t.Errorf("start event ProviderOptions = %v, want empty", po)
	}
	h, _ := naportsField(start[0].Event, "Headers")
	if h.Len() != 0 {
		t.Errorf("start event Headers = %v, want none", h)
	}
	// The whole of every published message, whatever the event type.
	for _, m := range all {
		for _, frag := range []string{"secret", "Bearer", "byok", "apiKey", "authorization"} {
			if strings.Contains(m.Walked, frag) {
				t.Errorf("%s message holds %q:\n%s", m.Type, frag, m.Walked)
			}
		}
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > redacts file urls and failed download urls from extract tracing
func TestTSPortNaportsExtractFileURLsAndFailedDownloadURLsNotPublished(t *testing.T) {
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	snapshot := naportsSubscribe(t)
	_, err := ExperimentalExtract(context.Background(), ExtractOptions{
		Model:  &testutil.MockExtractionModel{},
		Fields: naportsExtractFields(),
		State: []provider.DecisionStatePart{provider.DecisionFilePart(types.FileContent{
			MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url},
		})},
		ExperimentalDownload: func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return nil, &providererrors.DownloadError{URL: url, Cause: errors.New("Download of " + url + " exceeded maximum size of 10 bytes.")}
		},
		ExperimentalTelemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true)},
	})
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || de.URL != url {
		t.Fatalf("the caller's error must keep the url: %v", err)
	}
	all := snapshot()
	var extractOrError []naportsPublished
	for _, m := range all {
		if strings.HasPrefix(string(m.Type), "experimental_onExtract") || m.Type == telemetry.DiagnosticEventOnError {
			extractOrError = append(extractOrError, m)
		}
	}
	if got := naportsTypes(extractOrError); !reflect.DeepEqual(got, []string{"experimental_onExtractStart", "onError"}) {
		t.Fatalf("published message types = %v, want the start and the error event only", got)
	}
	if len(extractOrError) != 2 {
		t.Fatalf("published %d messages, want 2", len(extractOrError))
	}
	for _, m := range all {
		if strings.Contains(m.Walked, "secret") || strings.Contains(m.Walked, "X-Amz-Signature") {
			t.Errorf("%s message holds the signed url:\n%s", m.Type, m.Walked)
		}
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > hides extraction inputs in tracing when inputs are not recorded
func TestTSPortNaportsExtractInputsHiddenWhenInputsNotRecorded(t *testing.T) {
	snapshot := naportsSubscribe(t)
	if _, err := ExperimentalExtract(context.Background(), ExtractOptions{
		Model: naportsExtractModel(), State: "Invoice INV-2041", Fields: naportsExtractFields(),
		ReferenceDate:         "2026-11-18",
		ExperimentalTelemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(false)},
	}); err != nil {
		t.Fatal(err)
	}
	all := snapshot()
	start := naportsOfType(all, telemetry.DiagnosticEventOnExtractStart)
	if len(start) != 1 {
		t.Fatalf("start messages = %d (types %v)", len(start), naportsTypes(all))
	}
	ev, ok := start[0].Event.(telemetry.ExtractStartEvent)
	if !ok {
		t.Fatalf("event is %T", start[0].Event)
	}
	// TS state ''. Go core passes the state as a list of parts, so the hidden
	// state is the empty value of its own kind.
	if rv := reflect.ValueOf(ev.State); ev.State != nil && rv.Len() != 0 {
		t.Errorf("State = %#v, want empty", ev.State)
	}
	if ev.ReferenceDate != "" || ev.ReferenceDateSet {
		t.Errorf("ReferenceDate = %q set=%v, want unset", ev.ReferenceDate, ev.ReferenceDateSet)
	}
	if rv := reflect.ValueOf(ev.Fields); ev.Fields != nil && rv.Len() != 0 {
		t.Errorf("Fields = %#v, want empty", ev.Fields)
	}
	// Every extract message: the state text, the reference date and the field
	// instructions are nowhere in it (the answer value is an output, not an input).
	for _, m := range all {
		if !strings.HasPrefix(string(m.Type), "experimental_onExtract") && !strings.HasPrefix(string(m.Type), "experimental_onExtraction") {
			continue
		}
		for _, frag := range []string{"Invoice INV-2041", "2026-11-18", "Invoice number"} {
			if strings.Contains(m.Walked, frag) {
				t.Errorf("%s message holds the input %q:\n%s", m.Type, frag, m.Walked)
			}
		}
	}
}
