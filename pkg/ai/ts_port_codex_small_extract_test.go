package ai

import (
	"context"
	"errors"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/extract/extract.test.ts :: extracts every field in one call and preserves metadata
func TestTSPortCodexSmallExtractPreservesMetadata(t *testing.T) {
	setupLogWarnings(t)
	var logged []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) { logged = append(logged, o) })

	warning := types.Warning{Type: "other", Message: "Provider note"}
	timestamp := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	reply := &provider.ExtractionResult{
		Answers:          port2genExtractAnswers(),
		Warnings:         []types.Warning{warning},
		Usage:            &provider.ExtractionUsage{InputTokens: port2genI(40), OutputTokens: port2genI(12)},
		ProviderMetadata: map[string]interface{}{"test": map[string]interface{}{"passes": 1}},
		Response: &provider.ExtractionResponseInfo{
			ID: "response", Timestamp: timestamp, ModelID: "actual-model",
			Headers: map[string]string{"x-request-id": "request"}, Body: map[string]interface{}{"raw": true},
		},
	}
	var modelContext context.Context
	model := &testutil.MockExtractionModel{
		DoExtractFunc: func(ctx context.Context, _ provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			modelContext = ctx
			return reply, nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	low := types.ReasoningLow
	fields := port2genExtractFields()
	result, err := ExperimentalExtract(ctx, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: fields, ReferenceDate: "2026-11-11",
		MaxOutputTokens: port2genI(200), Reasoning: &low,
		Headers:         map[string]string{"custom": "value"},
		ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"option": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.ExtractCalls) != 1 {
		t.Fatalf("calls = %d", len(model.ExtractCalls))
	}
	if modelContext == nil || modelContext.Err() != nil {
		t.Fatalf("provider context = %v, want active", modelContext)
	}
	cancel()
	if !errors.Is(modelContext.Err(), context.Canceled) {
		t.Error("provider context did not observe caller cancellation")
	}
	call := model.ExtractCalls[0]
	if !reflect.DeepEqual(call.State, []provider.DecisionStatePart{provider.DecisionTextPart(port2genExtractState)}) {
		t.Fatalf("state = %#v", call.State)
	}
	if !reflect.DeepEqual(call.Fields, fields) || call.ReferenceDate != "2026-11-11" ||
		call.MaxOutputTokens == nil || *call.MaxOutputTokens != 200 || call.Reasoning == nil || *call.Reasoning != types.ReasoningLow ||
		!reflect.DeepEqual(call.ProviderOptions, map[string]interface{}{"test": map[string]interface{}{"option": true}}) {
		t.Fatalf("call = %+v", call)
	}
	if len(call.Headers) != 2 || call.Headers["custom"] != "value" || !strings.Contains(call.Headers["User-Agent"]+call.Headers["user-agent"], "ai/") {
		t.Fatalf("headers = %v", call.Headers)
	}
	if port2genExtractState[8:16] != "INV-2041" || port2genExtractState[70:73] != "Ana" {
		t.Fatal("fixture offsets are wrong")
	}
	if !reflect.DeepEqual(result.Answers, port2genExtractAnswers()) {
		t.Fatalf("answers = %#v", result.Answers)
	}
	if !reflect.DeepEqual(result.ProviderMetadata, map[string]interface{}{"test": map[string]interface{}{"passes": 1}}) {
		t.Fatalf("metadata = %v", result.ProviderMetadata)
	}
	if !reflect.DeepEqual(result.Usage, ExtractUsage{InputTokens: port2genI(40), OutputTokens: port2genI(12), TotalTokens: port2genI(52)}) {
		t.Fatalf("usage = %+v", result.Usage)
	}
	want := ExtractResponse{ID: "response", Timestamp: timestamp, ModelID: "actual-model", Headers: map[string]string{"x-request-id": "request"}, Body: map[string]interface{}{"raw": true}}
	if !reflect.DeepEqual(result.Response, want) {
		t.Fatalf("response = %+v", result.Response)
	}
	if !reflect.DeepEqual(result.Warnings, []types.Warning{warning}) {
		t.Fatalf("warnings = %v", result.Warnings)
	}
	if len(logged) != 1 || logged[0].Provider != model.Provider() || logged[0].Model != model.ModelID() ||
		!reflect.DeepEqual(logged[0].Warnings, []types.Warning{warning}) {
		t.Fatalf("logged = %+v", logged)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: normalizes empty answers and preserves text %j and metadata
func TestTSPortCodexSmallExtractNormalizedAnswers(t *testing.T) {
	for _, value := range []string{"", " INV-2041 ", "   "} {
		answers := port2genExtractAnswers()
		answers["invoiceNumber"] = provider.ExtractionAnswer{
			Type: "text", Value: value, Confidence: port2genP(0.98),
			Source: &provider.ExtractionSource{Type: "text", Part: 0, Start: 8, End: 16},
		}
		answers["dueDate"] = provider.ExtractionAnswer{Type: "date", Value: ""}
		answers["contacts"] = provider.ExtractionAnswer{
			Type: "list", Value: []interface{}{}, Items: []provider.ExtractionListItem{},
			Confidence: port2genP(0.8), PNull: port2genP(0.9),
		}
		result, err := port2genExtract(t, ExtractOptions{
			Model: port2genExtractModelAnswers(answers), State: port2genExtractState, Fields: port2genExtractFields(),
		})
		if err != nil {
			t.Fatal(err)
		}
		want := port2genExtractAnswers()
		wantText := provider.ExtractionAnswer{
			Type: "text", Confidence: port2genP(0.98),
			Source: &provider.ExtractionSource{Type: "text", Part: 0, Start: 8, End: 16},
		}
		if value != "" {
			wantText.Value = value
		}
		want["invoiceNumber"] = wantText
		want["dueDate"] = provider.ExtractionAnswer{Type: "date"}
		want["contacts"] = provider.ExtractionAnswer{Type: "list", Confidence: port2genP(0.8), PNull: port2genP(0.9)}
		if !reflect.DeepEqual(result.Answers, want) {
			t.Errorf("%q: answers = %#v, want %#v", value, result.Answers, want)
		}
		wantOriginal := provider.ExtractionAnswer{
			Type: "list", Value: []interface{}{}, Items: []provider.ExtractionListItem{},
			Confidence: port2genP(0.8), PNull: port2genP(0.9),
		}
		if !reflect.DeepEqual(answers["contacts"], wantOriginal) {
			t.Errorf("provider list was modified: %#v", answers["contacts"])
		}
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: accepts null values for fields the state does not contain
func TestTSPortCodexSmallExtractAcceptsNullValues(t *testing.T) {
	empty := map[string]provider.ExtractionAnswer{}
	for id, f := range port2genExtractFields() {
		empty[id] = provider.ExtractionAnswer{Type: f.Type}
	}
	result, err := port2genExtract(t, ExtractOptions{Model: port2genExtractModelAnswers(empty), State: "", Fields: port2genExtractFields()})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Answers, empty) {
		t.Fatalf("answers = %#v", result.Answers)
	}
	if result.Usage.InputTokens != nil || result.Usage.OutputTokens != nil || result.Usage.TotalTokens != nil {
		t.Fatalf("usage = %+v", result.Usage)
	}
	if result.Response.Timestamp.IsZero() || !reflect.DeepEqual(result.Response, ExtractResponse{Timestamp: result.Response.Timestamp, ModelID: "mock-model-id"}) {
		t.Fatalf("response = %+v", result.Response)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: rejects unsupported types before any provider I/O
func TestTSPortCodexSmallExtractUnsupportedTypesBeforeIO(t *testing.T) {
	model := port2genExtractModel(nil)
	model.FieldTypes = []string{"text"}
	_, err := port2genExtract(t, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
		FieldOrder: []string{"invoiceNumber", "total", "dueDate", "dueTime", "dueAt", "callWithin", "contacts"},
	})
	var target *providererrors.ExtractionUnsupportedFieldTypeError
	if !errors.As(err, &target) || target.FieldID != "total" || target.FieldType != "number" ||
		target.Provider != model.Provider() || target.ModelID != model.ModelID() {
		t.Errorf("error = %#v, want unsupported total (number) from the given model", err)
	}
	if len(model.ExtractCalls) != 0 {
		t.Error("model was called")
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: rejects refused fields with a refusal error without retrying (%s)
func TestTSPortCodexSmallExtractRejectsRefusedFieldsWithoutRetrying(t *testing.T) {
	for _, refused := range [][]string{{"total"}, {"total", "contacts"}} {
		answers := port2genExtractAnswers()
		for _, id := range refused {
			answers[id] = provider.ExtractionAnswer{Type: "refusal"}
		}
		model := port2genExtractModelAnswers(answers)
		_, err := port2genExtract(t, ExtractOptions{
			Model: model, State: port2genExtractState, Fields: port2genExtractFields(),
			FieldOrder: []string{"invoiceNumber", "total", "dueDate", "dueTime", "dueAt", "callWithin", "contacts"},
		})
		var target *providererrors.ExtractionRefusalError
		if !errors.As(err, &target) {
			t.Fatalf("%v: err = %v", refused, err)
		}
		if !reflect.DeepEqual(target.FieldIDs, refused) || target.Provider != model.Provider() || target.ModelID != model.ModelID() {
			t.Fatalf("%v: error = %+v", refused, target)
		}
		if len(model.ExtractCalls) != 1 {
			t.Fatalf("%v: calls = %d", refused, len(model.ExtractCalls))
		}
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: input validation > rejects %s before any provider I/O
func TestTSPortCodexSmallExtractInputValidation(t *testing.T) {
	text := map[string]provider.ExtractionField{"name": {Type: "text"}}
	cases := []struct {
		name          string
		fields        map[string]provider.ExtractionField
		referenceDate string
		state         interface{}
	}{
		{"an empty field map", map[string]provider.ExtractionField{}, "", port2genExtractState},
		{"decimals above 6", map[string]provider.ExtractionField{"total": {Type: "number", Decimals: port2genI(7)}}, "", port2genExtractState},

		{"an unknown duration unit", map[string]provider.ExtractionField{"wait": {Type: "duration", Unit: "fortnights"}}, "", port2genExtractState},
		{"an unknown list item type", map[string]provider.ExtractionField{"names": {Type: "list", Items: "time"}}, "", port2genExtractState},
		{"non-finite instructions", map[string]provider.ExtractionField{"total": {Type: "number", Instructions: map[string]interface{}{"max": math.Inf(1)}}}, "", port2genExtractState},
		{"a malformed reference date", text, "11/11/2026", port2genExtractState},
		{"an impossible reference date", text, "2026-02-30", port2genExtractState},
	}
	for _, tc := range cases {
		model := port2genExtractModel(nil)
		_, err := port2genExtract(t, ExtractOptions{Model: model, State: tc.state, Fields: tc.fields, ReferenceDate: tc.referenceDate})
		var target *providererrors.InvalidArgumentError
		if !errors.As(err, &target) {
			t.Fatalf("%s: err = %v, want InvalidArgumentError", tc.name, err)
		}
		if len(model.ExtractCalls) != 0 {
			t.Fatalf("%s: model was called", tc.name)
		}
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: response validation > rejects %s
func TestTSPortCodexSmallExtractResponseValidation(t *testing.T) {
	state := port2genExtractState
	cases := []struct {
		name     string
		override map[string]provider.ExtractionAnswer
		remove   string
	}{
		{name: "a missing answer", remove: "total"},
		{name: "an extra answer", override: map[string]provider.ExtractionAnswer{"extra": {Type: "text", Value: "x"}}},
		{name: "a wrong answer type", override: map[string]provider.ExtractionAnswer{"total": {Type: "text", Value: "1250"}}},
		{name: "a string number", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: "1250"}}},
		{name: "a non-finite number", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: math.Inf(1)}}},
		{name: "too many decimals", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: 1250.005}}},
		{name: "a malformed date", override: map[string]provider.ExtractionAnswer{"dueDate": {Type: "date", Value: "03/03/2027"}}},
		{name: "an impossible date", override: map[string]provider.ExtractionAnswer{"dueDate": {Type: "date", Value: "2027-02-29"}}},
		{name: "an impossible time", override: map[string]provider.ExtractionAnswer{"dueTime": {Type: "time", Value: "24:00"}}},
		{name: "a datetime without a time", override: map[string]provider.ExtractionAnswer{"dueAt": {Type: "datetime", Value: "2027-03-03"}}},
		{name: "a datetime with an impossible date", override: map[string]provider.ExtractionAnswer{"dueAt": {Type: "datetime", Value: "2027-13-03T17:30Z"}}},
		{name: "a negative duration", override: map[string]provider.ExtractionAnswer{"callWithin": {Type: "duration", Value: -2.0}}},
		{name: "a list with a wrong item type", override: map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Value: []interface{}{"Ana", 2.0}}}},
		{name: "a list that is not an array", override: map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Value: "Ana, Bo"}}},
		{name: "list item entries that do not match the values", override: map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Value: []interface{}{"Ana"}, Items: []provider.ExtractionListItem{{}, {}}}}},
		{name: "a list with an absent element represented as nil", override: map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Value: []interface{}{"Ana", nil}}}},
		{name: "list item entries without values", override: map[string]provider.ExtractionAnswer{"contacts": {Type: "list", Items: []provider.ExtractionListItem{}}}},

		{name: "a pNull above 1", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: 1250.0, PNull: port2genP(1.5)}}},

		{name: "a negative confidence", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Value: 1250.0, Confidence: port2genP(-0.1)}}},
		{name: "an invalid guess", override: map[string]provider.ExtractionAnswer{"total": {Type: "number", Guess: "x"}}},
		{name: "a source past the end of the text", override: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041", Source: &provider.ExtractionSource{Type: "text", Part: 0, Start: 8, End: len(state) + 1}}}},
		{name: "an empty source span", override: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041", Source: &provider.ExtractionSource{Type: "text", Part: 0, Start: 8, End: 8}}}},
		{name: "a source part outside the state", override: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041", Source: &provider.ExtractionSource{Type: "text", Part: 1, Start: 0, End: 1}}}},
		{name: "a file source on a text part", override: map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041", Source: &provider.ExtractionSource{Type: "file", Part: 0}}}},
	}
	for _, tc := range cases {
		merged := port2genExtractAnswers()
		for id, a := range tc.override {
			merged[id] = a
		}
		if tc.remove != "" {
			delete(merged, tc.remove)
		}
		_, err := port2genExtract(t, ExtractOptions{Model: port2genExtractModelAnswers(merged), State: state, Fields: port2genExtractFields()})
		var target *providererrors.InvalidResponseDataError
		if !errors.As(err, &target) {
			t.Fatalf("%s: err = %v, want InvalidResponseDataError", tc.name, err)
		}
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: response validation > accepts sources that point into later text parts and file parts
func TestTSPortCodexSmallExtractAcceptsSourcesInLaterTextPartsAndFileParts(t *testing.T) {
	model := port2genExtractModelAnswers(map[string]provider.ExtractionAnswer{
		"invoiceNumber": {Type: "text", Value: "INV-2041", Source: &provider.ExtractionSource{Type: "text", Part: 2, Start: 0, End: 8}},
		"total":         {Type: "number", Value: 1250.0, Source: &provider.ExtractionSource{Type: "file", Part: 1}},
	})
	fields := port2genExtractFields()
	result, err := port2genExtract(t, ExtractOptions{
		Model: model,
		State: []provider.DecisionStatePart{
			provider.DecisionTextPart("Header"),
			provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{0x25, 0x50, 0x44, 0x46}}}),
			provider.DecisionTextPart("INV-2041"),
		},
		Fields: map[string]provider.ExtractionField{"invoiceNumber": fields["invoiceNumber"], "total": fields["total"]},
	})
	if err != nil || result == nil {
		t.Fatal(err)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: honors maxRetries: 0
func TestTSPortCodexSmallExtractHonorsMaxRetriesZero(t *testing.T) {
	boom := &providererrors.ProviderError{Message: "Overloaded", StatusCode: 529}
	calls := 0
	model := &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
		calls++
		return nil, boom
	}}
	_, err := port2genExtract(t, ExtractOptions{Model: model, State: port2genExtractState, Fields: port2genExtractFields(), MaxRetries: port2genI(0)})
	if err != boom || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: stops before provider I/O when a file download fails
func TestTSPortCodexSmallExtractDownload404BeforeIO(t *testing.T) {
	tsPC15StubDNS(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	model := port2genExtractModel(nil)
	const url = "https://example.com/invoice.pdf"
	fetch := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
		tsPC15Once(tsPC15Resp(404, "", nil, nil)),
	}}
	_, err := ExperimentalExtract(ctx, ExtractOptions{
		Model: model, Fields: port2genExtractFields(),
		State:                port2genURLFile(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}),
		ExperimentalDownload: CreateDownload(&DownloadOptions{Transport: fetch}),
	})
	var downloadErr *providererrors.DownloadError
	if !errors.As(err, &downloadErr) || downloadErr.StatusCode != 404 {
		t.Errorf("error = %#v, want a 404 download error", err)
	}
	if got := fetch.calls(); !slices.Equal(got, []string{url}) || len(model.ExtractCalls) != 0 {
		t.Errorf("transport calls = %v, model calls = %d", got, len(model.ExtractCalls))
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: stops before provider I/O when the download transport blocks a URL
func TestTSPortCodexSmallExtractBlockedDownloadBeforeIO(t *testing.T) {
	tsPC15StubDNS(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	model := port2genExtractModel(nil)
	const url = "https://attacker.example/invoice.pdf"
	reason := errors.New("Blocked private DNS address")
	fetch := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
		func(*http.Request) (*http.Response, error) { return nil, reason },
	}}
	global := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
		func(*http.Request) (*http.Response, error) { return nil, errors.New("unexpected default transport") },
	}}
	previous := downloadTransport
	downloadTransport = func() http.RoundTripper { return global }
	t.Cleanup(func() { downloadTransport = previous })
	_, err := ExperimentalExtract(ctx, ExtractOptions{
		Model: model, Fields: port2genExtractFields(),
		State:                port2genURLFile(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}),
		ExperimentalDownload: CreateDownload(&DownloadOptions{Transport: fetch}),
	})
	var downloadErr *providererrors.DownloadError
	if !errors.As(err, &downloadErr) || !errors.Is(downloadErr.Cause, reason) {
		t.Errorf("error = %#v, want a DownloadError with the original rejection cause", err)
	}
	if got := fetch.calls(); !slices.Equal(got, []string{url}) || len(global.calls()) != 0 || len(model.ExtractCalls) != 0 {
		t.Errorf("custom calls = %v, default calls = %v, model calls = %d", got, global.calls(), len(model.ExtractCalls))
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: telemetry > emits operation and model-call lifecycle events
func TestTSPortCodexSmallExtractTelemetryEmitsOperationAndModelCallLifecycleEvents(t *testing.T) {
	mock := &port2genExtractIntegration{}
	answers := port2genExtractAnswers()
	answers["contacts"] = provider.ExtractionAnswer{Type: "list", Value: []interface{}{}}
	model := port2genExtractModel(&provider.ExtractionResult{
		Answers: answers,
		Usage:   &provider.ExtractionUsage{InputTokens: port2genI(40), OutputTokens: port2genI(12)},
	})
	var callbackStart ExtractOnStartEvent
	var callbackEnd ExtractOnEndEvent
	fields := port2genExtractFields()
	_, err := port2genExtract(t, ExtractOptions{
		Model: model, State: port2genExtractState, Fields: fields, ReferenceDate: "2026-11-18",
		ExperimentalTelemetry: port2genTelemetry(mock, func(o *telemetry.Options) {
			o.FunctionID = "extract-test"
			o.RecordInputs = telemetry.Bool(false)
			o.RecordOutputs = telemetry.Bool(true)
			o.IncludeRuntimeContext = map[string]bool{}
		}),
		RuntimeContext: map[string]interface{}{"requestId": "request-1", "secret": "hidden"},
		OnStart: func(e ExtractOnStartEvent) {
			mock.mu.Lock()
			mock.events = append(mock.events, "extractOnStart")
			mock.mu.Unlock()
			callbackStart = e
		},
		OnEnd: func(e ExtractOnEndEvent) {
			mock.mu.Lock()
			mock.events = append(mock.events, "extractOnEnd")
			mock.mu.Unlock()
			callbackEnd = e
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.genericC != 0 {
		t.Fatalf("generic start/end handlers were called %d times", mock.genericC)
	}
	want := []string{"extractOnStart", "experimental_onExtractStart", "experimental_onExtractionModelCallStart", "experimental_onExtractionModelCallEnd", "extractOnEnd", "experimental_onExtractEnd"}
	if !reflect.DeepEqual(mock.events, want) {
		t.Fatalf("events = %v", mock.events)
	}
	start := mock.starts[0]
	if start.OperationID != "ai.extract" || start.ModelProvider != "mock-provider" || start.ModelID != "mock-model-id" ||
		start.MaxRetries != 2 || start.CallID == "" || start.AIVersion != sdkversion.Version || start.Settings.FunctionID != "extract-test" ||
		len(start.RuntimeContext) != 0 || start.Settings.RecordInputs == nil || *start.Settings.RecordInputs ||
		start.Settings.RecordOutputs == nil || !*start.Settings.RecordOutputs {
		t.Fatalf("start = %+v", start)
	}
	mcStart, mcEnd, end := mock.mcStarts[0], mock.mcEnds[0], mock.ends[0]
	if mcStart.CallID != start.CallID || mcStart.OperationID != "ai.extract.doExtract" || mcEnd.CallID != start.CallID || mcEnd.OperationID != "ai.extract.doExtract" || end.CallID != start.CallID ||
		end.OperationID != "ai.extract" || len(end.RuntimeContext) != 0 {
		t.Fatalf("call ids / operation ids differ: %+v %+v %+v", mcStart, mcEnd, end)
	}
	wantAnswers := port2genExtractAnswers()
	wantAnswers["contacts"] = provider.ExtractionAnswer{Type: "list"}
	if !reflect.DeepEqual(mcEnd.Answers, wantAnswers) || !reflect.DeepEqual(end.Answers, wantAnswers) {
		t.Fatalf("answers = %#v / %#v", mcEnd.Answers, end.Answers)
	}
	inputTokens, outputTokens, totalTokens := int64(40), int64(12), int64(52)
	if !reflect.DeepEqual(mcEnd.Usage.InputTokens, &inputTokens) || !reflect.DeepEqual(mcEnd.Usage.OutputTokens, &outputTokens) ||
		!reflect.DeepEqual(end.Usage.InputTokens, &inputTokens) || !reflect.DeepEqual(end.Usage.OutputTokens, &outputTokens) ||
		!reflect.DeepEqual(end.Usage.TotalTokens, &totalTokens) {
		t.Fatalf("usage = %+v %+v", mcEnd.Usage, end.Usage)
	}
	// recordInputs false: no inputs reach integrations.
	for i, s := range []interface{}{start.State, mcStart.State, mcEnd.State, end.State} {
		wantState := interface{}("")
		if i == 1 || i == 2 {
			wantState = []provider.DecisionStatePart{}
		}
		if !reflect.DeepEqual(s, wantState) {
			t.Fatalf("event %d state = %#v, want %#v", i, s, wantState)
		}
	}
	for i, f := range []interface{}{start.Fields, mcStart.Fields, mcEnd.Fields, end.Fields} {
		if m, ok := f.(map[string]interface{}); !ok || len(m) != 0 {
			t.Fatalf("event %d fields = %#v", i, f)
		}
	}
	if start.ReferenceDate != "" || mcStart.ReferenceDate != "" || mcEnd.ReferenceDate != "" || end.ReferenceDate != "" {
		t.Fatal("reference date reached integrations")
	}
	// The lifecycle callbacks get the unredacted events.
	if callbackStart.OperationID != "ai.extract" || callbackStart.State != port2genExtractState || !reflect.DeepEqual(callbackStart.Fields, fields) ||
		callbackStart.ReferenceDate != "2026-11-18" ||
		!reflect.DeepEqual(callbackStart.RuntimeContext, map[string]interface{}{"requestId": "request-1", "secret": "hidden"}) {
		t.Fatalf("callbackStart = %+v", callbackStart)
	}
	if callbackEnd.OperationID != "ai.extract" || !reflect.DeepEqual(callbackEnd.RuntimeContext, map[string]interface{}{"requestId": "request-1", "secret": "hidden"}) ||
		!reflect.DeepEqual(callbackEnd.Answers, wantAnswers) || *callbackEnd.Usage.TotalTokens != 52 {
		t.Fatalf("callbackEnd = %+v", callbackEnd)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: telemetry > redacts file urls and references from state sent to integrations
func TestTSPortCodexSmallExtractTelemetryRedactsFileURLsAndReferences(t *testing.T) {
	mock := &port2genExtractIntegration{}
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	state := []provider.DecisionStatePart{
		provider.DecisionTextPart("Invoice"),
		provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}),
		provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", URL: url}),
		provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: map[string]string{"openai": "secret-reference"}}}),
		provider.DecisionFilePart(types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: map[string]string{"openai": "secret-bare-reference"}}}),
	}
	var start ExtractOnStartEvent
	_, err := port2genExtract(t, ExtractOptions{
		Model:  port2genExtractModelAnswers(map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041"}}),
		State:  state,
		Fields: map[string]provider.ExtractionField{"invoiceNumber": port2genExtractFields()["invoiceNumber"]},
		ExperimentalDownload: func(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
			out := make([]*DownloadResult, len(reqs))
			for i := range reqs {
				out[i] = &DownloadResult{Data: []byte{1, 2, 3}, MediaType: "application/pdf"}
			}
			return out, nil
		},
		ExperimentalTelemetry: port2genTelemetry(mock, nil),
		OnStart:               func(e ExtractOnStartEvent) { start = e },
	})
	if err != nil {
		t.Fatal(err)
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	got := mock.starts[0].State.([]provider.DecisionStatePart)
	if strings.Contains(port2genJSON(t, []interface{}{mock.starts[0].State, mock.starts[0].Fields, mock.starts[0].Headers, mock.starts[0].ProviderOptions}), "secret") {
		t.Fatalf("event leaked: %s", port2genJSON(t, []interface{}{mock.starts[0].State, mock.starts[0].Fields, mock.starts[0].Headers, mock.starts[0].ProviderOptions}))
	}
	if len(got) != 5 || !reflect.DeepEqual(got[0], provider.DecisionTextPart("Invoice")) {
		t.Fatalf("state = %#v", got)
	}
	for i := 1; i < 5; i++ {
		if got[i].Type != "file" || got[i].File == nil || got[i].File.MediaType != "application/pdf" || got[i].File.FileData.Type != types.FileDataTypeData || got[i].File.FileData.DataString != "[redacted]" {
			t.Fatalf("part %d not redacted: %+v", i, got[i].File)
		}
	}
	// The callback gets the caller's state unchanged.
	if cs, ok := start.State.([]provider.DecisionStatePart); !ok || len(cs) != len(state) || &cs[0] != &state[0] {
		t.Fatalf("callback state = %#v", start.State)
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: telemetry > strips part provider options from extraction telemetry only
func TestTSPortCodexSmallExtractStripsPartOptionsOnlyInTelemetry(t *testing.T) {
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	options := map[string]interface{}{"anthropic": map[string]interface{}{"title": "private-title", "context": "private-context"}}
	text := provider.DecisionTextPart("Invoice")
	text.ProviderOptions = options
	jsonPart := provider.DecisionJSONPart(map[string]interface{}{"providerOptions": map[string]interface{}{"user": map[string]interface{}{"value": "keep"}}})
	file := provider.DecisionFilePart(types.FileContent{
		MediaType: "application/pdf", ProviderOptions: options,
		FileData: types.FileData{Type: types.FileDataTypeURL, URL: url},
	})
	state := []provider.DecisionStatePart{text, file, jsonPart}
	model := port2genExtractModelAnswers(map[string]provider.ExtractionAnswer{"invoiceNumber": {Type: "text", Value: "INV-2041"}})
	events := &port2genExtractIntegration{}
	bytes := []byte{1, 2, 3}
	_, err := port2genExtract(t, ExtractOptions{
		Model: model, State: state, Fields: map[string]provider.ExtractionField{"invoiceNumber": port2genExtractFields()["invoiceNumber"]},
		ExperimentalDownload: func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
			out := make([]*DownloadResult, len(requests))
			for i := range requests {
				out[i] = &DownloadResult{Data: bytes, MediaType: "application/pdf"}
			}
			return out, nil
		},
		ExperimentalTelemetry: port2genTelemetry(events, func(o *telemetry.Options) { o.RecordInputs = telemetry.Bool(true) }),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state[0].ProviderOptions, options) || state[1].File.FileData.URL != url ||
		!reflect.DeepEqual(state[1].File.ProviderOptions, options) {
		t.Errorf("caller state modified: %#v", state)
	}
	if len(model.ExtractCalls) != 1 {
		t.Fatalf("model calls = %d", len(model.ExtractCalls))
	}
	modelState := model.ExtractCalls[0].State.([]provider.DecisionStatePart)
	if len(modelState) != 3 || !reflect.DeepEqual(modelState[0], text) || !reflect.DeepEqual(modelState[2], jsonPart) ||
		modelState[1].Type != "file" || modelState[1].File == nil ||
		!reflect.DeepEqual(modelState[1].File.ProviderOptions, options) || modelState[1].File.MediaType != "application/pdf" ||
		modelState[1].File.FileData.Type != types.FileDataTypeData || !slices.Equal(modelState[1].File.FileData.Data, bytes) {
		t.Fatalf("model state = %s", port2genJSON(t, modelState))
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	if len(events.states) != 4 {
		t.Fatalf("telemetry calls = %d", len(events.states))
	}
	for i, state := range events.states {
		got, ok := state.([]provider.DecisionStatePart)
		if !ok || len(got) != 3 || !reflect.DeepEqual(got[0], provider.DecisionTextPart("Invoice")) ||
			!reflect.DeepEqual(got[2], jsonPart) || got[1].Type != "file" || got[1].File == nil ||
			got[1].File.ProviderOptions != nil || got[1].File.MediaType != "application/pdf" ||
			got[1].File.FileData.Type != types.FileDataTypeData {
			t.Fatalf("event %d state = %s", i, port2genJSON(t, state))
		}
		data := got[1].File.FileData
		if i == 1 || i == 2 {
			if !slices.Equal(data.Data, bytes) || data.DataString != "" || data.URL != "" {
				t.Errorf("model event %d data = %#v", i, data)
			}
		} else if data.DataString != "[redacted]" || len(data.Data) != 0 || data.URL != "" {
			t.Errorf("operation event %d data = %#v", i, data)
		}
	}
}

// TS: packages/ai/src/extract/extract.test.ts :: telemetry > redacts the url of a failed download from telemetry errors
func TestTSPortCodexSmallExtractTelemetryRedactsFailedDownloadURL(t *testing.T) {
	mock := &port2genExtractIntegration{}
	const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
	model := port2genExtractModel(nil)
	_, err := port2genExtract(t, ExtractOptions{
		Model: model, Fields: port2genExtractFields(),
		State: port2genURLFile(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}),
		ExperimentalDownload: func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
			return nil, &providererrors.DownloadError{URL: url, Message: "Download of " + url + " exceeded maximum size of 10 bytes."}
		},
		ExperimentalTelemetry: port2genTelemetry(mock, nil),
	})
	var raw *providererrors.DownloadError
	if !errors.As(err, &raw) || raw.URL != url {
		t.Fatalf("caller error = %v", err)
	}
	if len(model.ExtractCalls) != 0 {
		t.Fatal("model was called")
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.errs) != 1 {
		t.Fatalf("errors = %d", len(mock.errs))
	}
	var delivered *providererrors.DownloadError
	if !errors.As(mock.errs[0].Error, &delivered) || strings.Contains(delivered.URL+" "+delivered.Error(), "secret") {
		t.Fatalf("delivered = %v", mock.errs[0].Error)
	}
}
