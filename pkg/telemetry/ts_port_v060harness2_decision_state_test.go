package telemetry_test

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

var stringifyPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0xff, 0xff}

func dataFile(extra func(*types.FileContent)) types.FileContent {
	f := types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: stringifyPNG}, Data: stringifyPNG, MediaType: "image/png", MimeType: "image/png"}
	if extra != nil {
		extra(&f)
	}
	return f
}

func urlFile(url, mediaType string) types.FileContent {
	return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}, URL: url, MediaType: mediaType, MimeType: mediaType}
}

// decisionStateAttr runs a decision start event and returns the recorded
// ai.decision.state text.
func decisionStateAttr(t *testing.T, state interface{}) string {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	i := telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})
	settings := &telemetry.Options{IsEnabled: telemetry.Bool(true)}
	ctx := i.OnDecideStart(context.Background(), telemetry.DecideStartEvent{Settings: settings, CallID: t.Name(), OperationID: "ai.decide", State: state})
	i.OnDecideEnd(ctx, telemetry.DecideEndEvent{DecideStartEvent: telemetry.DecideStartEvent{Settings: settings, CallID: t.Name(), OperationID: "ai.decide"}})
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	for _, kv := range spans[0].Attributes() {
		if kv.Key == "ai.decision.state" {
			return kv.Value.AsString()
		}
	}
	t.Fatal("no ai.decision.state")
	return ""
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyDecisionStateForTelemetry > serializes public and normalized image data: %j
// The seven TS spellings of the bytes (typed array, Buffer, ArrayBuffer,
// base64 string, tagged data) are Go's two: raw bytes and a base64 string.
func TestTSPortStringifyDecisionStateImageData(t *testing.T) {
	want := `[{"type":"text","text":"Inspect."},{"type":"file","mediaType":"image/png","filename":"image.png","data":"iVBOR///"},{"type":"json","value":[1,null]}]`
	for name, file := range map[string]types.FileContent{
		"bytes":         dataFile(func(f *types.FileContent) { f.Filename = "image.png" }),
		"base64 string": {FileData: types.FileData{Type: types.FileDataTypeData, DataString: "iVBOR///"}, MediaType: "image/png", MimeType: "image/png", Filename: "image.png"},
	} {
		t.Run(name, func(t *testing.T) {
			got := decisionStateAttr(t, []provider.DecisionStatePart{
				provider.DecisionTextPart("Inspect."), provider.DecisionFilePart(file), provider.DecisionJSONPart([]interface{}{1, nil})})
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyDecisionStateForTelemetry > preserves shorthand state and empty parts
func TestTSPortStringifyDecisionStateShorthand(t *testing.T) {
	for _, tc := range []struct {
		state interface{}
		want  string
	}{
		{"Inspect.", `"Inspect."`},
		{map[string]interface{}{"message": "Inspect."}, `{"message":"Inspect."}`},
		{[]provider.DecisionStatePart{}, `[]`},
	} {
		if got := decisionStateAttr(t, tc.state); got != tc.want {
			t.Errorf("state %v: got %s, want %s", tc.state, got, tc.want)
		}
	}
}

// TS: packages/otel/src/stringify-for-telemetry.test.ts :: stringifyDecisionStateForTelemetry > serializes file URLs, references, and inline text
func TestTSPortStringifyDecisionStateFileForms(t *testing.T) {
	files := []struct {
		file types.FileContent
		want string
	}{
		{urlFile("https://example.com/image.png", "image/png"), `"https://example.com/image.png"`},
		{types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: map[string]string{"test": "file-1"}}, MediaType: "image/png"}, `{"test":"file-1"}`},
		{types.FileContent{FileData: types.FileData{Type: types.FileDataTypeText, Text: "Inline text"}, MediaType: "image/png"}, `"Inline text"`},
	}
	for _, tc := range files {
		got := decisionStateAttr(t, []provider.DecisionStatePart{provider.DecisionFilePart(tc.file)})
		if want := `[{"type":"file","mediaType":"image/png","data":` + tc.want + `}]`; got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
