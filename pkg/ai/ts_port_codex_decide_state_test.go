package ai

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func codexDecideFilePart(mediaType, url string) provider.DecisionStatePart {
	return provider.DecisionFilePart(types.FileContent{
		MediaType: mediaType,
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: url},
	})
}

// TS: packages/ai/src/decide/decide.test.ts :: treats an empty array as an empty list of state parts
func TestCodexDecideEmptyStateParts(t *testing.T) {
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: []provider.DecisionStatePart{}, Questions: decisionQuestionsFixture()})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	parts, ok := model.calls[0].State.([]provider.DecisionStatePart)
	if !ok || len(parts) != 0 {
		t.Errorf("expected an empty list of provider parts, got %#v", model.calls[0].State)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: downloads image URLs and sends their bytes to the decision model
func TestCodexDecideDownloadsImage(t *testing.T) {
	tsPC15StubDNS(t)
	var injectedCalls, defaultCalls atomic.Int32
	previous := downloadTransport
	downloadTransport = func() http.RoundTripper {
		return r91genRoundTripper(func(*http.Request) (*http.Response, error) {
			defaultCalls.Add(1)
			return nil, errors.New("default transport")
		})
	}
	t.Cleanup(func() { downloadTransport = previous })
	image := []byte{0x89, 0x50, 0x4e, 0x47}
	download := CreateDownload(&DownloadOptions{Transport: r91genRoundTripper(func(r *http.Request) (*http.Response, error) {
		injectedCalls.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"image/png"}},
			Body: io.NopCloser(bytes.NewReader(image)), Request: r,
		}, nil
	})})
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: []provider.DecisionStatePart{codexDecideFilePart("image", "https://example.com/package.png")},
		Questions: decisionQuestionsFixture(), ExperimentalDownload: download,
	})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	codexDecideEqual(t, "download calls", injectedCalls.Load(), int32(1))
	codexDecideEqual(t, "default transport uses", defaultCalls.Load(), int32(0))
	codexDecideEqual(t, "provider state", model.calls[0].State, []provider.DecisionStatePart{provider.DecisionFilePart(types.FileContent{
		MediaType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47},
		FileData: types.FileData{Type: types.FileDataTypeData, MediaType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47}},
	})})
}

// TS: packages/ai/src/decide/decide.test.ts :: stops before provider I/O when an image download fails
func TestCodexDecideMissingImage(t *testing.T) {
	tsPC15StubDNS(t)
	previous := downloadTransport
	downloadTransport = func() http.RoundTripper {
		return r91genRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
		})
	}
	t.Cleanup(func() { downloadTransport = previous })
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: []provider.DecisionStatePart{codexDecideFilePart("image/png", "https://example.com/missing.png")},
		Questions: decisionQuestionsFixture(), ExperimentalDownload: CreateDownload(nil),
	})
	var download *providererrors.DownloadError
	if !errors.As(err, &download) || download.StatusCode != http.StatusNotFound {
		t.Errorf("expected DownloadError with status 404, got %v", err)
	}
	codexDecideEqual(t, "provider calls", len(model.calls), 0)
}

// TS: packages/ai/src/decide/decide.test.ts :: rejects remote file state without a download hook
func TestCodexDecideRequiresDownloadHook(t *testing.T) {
	var fetched atomic.Int32
	previous := downloadTransport
	downloadTransport = func() http.RoundTripper {
		fetched.Add(1)
		return r91genRoundTripper(func(*http.Request) (*http.Response, error) { return nil, errors.New("unexpected download") })
	}
	t.Cleanup(func() { downloadTransport = previous })
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: []provider.DecisionStatePart{codexDecideFilePart("image/png", "https://attacker.example/package.png")},
		Questions: decisionQuestionsFixture(),
	})
	var download *providererrors.DownloadError
	if !errors.As(err, &download) || !strings.Contains(download.Error(), "experimental_download") {
		t.Errorf("expected DownloadError about experimental_download, got %v", err)
	}
	codexDecideEqual(t, "fetch attempts", fetched.Load(), int32(0))
	codexDecideEqual(t, "provider calls", len(model.calls), 0)
}

// TS: packages/ai/src/decide/decide.test.ts :: normalizes public state into provider parts: $state
func TestCodexDecideNormalizesState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state any
		want  []provider.DecisionStatePart
	}{
		{"text", "Inspect this package.", []provider.DecisionStatePart{provider.DecisionTextPart("Inspect this package.")}},
		{"object", map[string]any{"product": "glass vase"}, []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]any{"product": "glass vase"})}},
		{"empty", []provider.DecisionStatePart{}, []provider.DecisionStatePart{}},
		{"ordered", []provider.DecisionStatePart{provider.DecisionJSONPart([]any{1.0, nil}), provider.DecisionTextPart("Inspect.")},
			[]provider.DecisionStatePart{provider.DecisionJSONPart([]any{1.0, nil}), provider.DecisionTextPart("Inspect.")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
			integration := &recordingStateIntegration{}
			var started any
			_, err := ExperimentalDecide(t.Context(), DecideOptions{
				Model: model, State: tc.state, Questions: decisionQuestionsFixture(),
				OnStart: func(e DecideOnStartEvent) { started = e.State },
				ExperimentalTelemetry: &telemetry.Options{
					IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integration},
				},
			})
			if err != nil || len(model.calls) < 1 {
				t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
			}
			codexDecideEqual(t, "operation start state", started, tc.state)
			integration.mu.Lock()
			defer integration.mu.Unlock()
			for field, got := range map[string]any{"provider state": model.calls[0].State, "model start state": integration.modelState} {
				parts, ok := got.([]provider.DecisionStatePart)
				if !ok || (len(tc.want) != 0 && !reflect.DeepEqual(parts, tc.want)) || len(parts) != len(tc.want) {
					t.Errorf("%s = %#v, want %#v", field, got, tc.want)
				}
			}
		})
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: preserves structured questions for provider calls and all lifecycle events
func TestCodexDecidePreservesStructuredQuestions(t *testing.T) {
	questionFixture := func() map[string]provider.DecisionQuestion {
		return map[string]provider.DecisionQuestion{
			"topic": {
				Type: "choice", Instructions: "Pick a \"team\".\nKeep this string.",
				Criteria: map[string]any{"billing": map[string]any{"includes": []any{"charges"}}, "support": []any{"help", map[string]any{"urgent": true}}, "other": nil},
			},
			"severity": {
				Type: "score", Instructions: map[string]any{"task": "Rate severity"},
				Criteria: []any{map[string]any{"level": "low"}, []any{"medium", "high"}, nil},
			},
			"refund": {
				Type: "boolean", Instructions: []any{"Refund?", map[string]any{"locale": "en"}},
				Criteria: map[string]any{"true": map[string]any{"requested": true}, "false": []any{"status only"}},
			},
			"noCriteria":    {Type: "boolean", Instructions: "No criteria."},
			"emptyCriteria": {Type: "boolean", Instructions: "Empty criteria.", Criteria: map[string]any{}},
			"nullCriteria":  {Type: "boolean", Instructions: "Null criteria.", Criteria: map[string]any{"true": nil, "false": nil}},
			"falseCriteria": {Type: "boolean", Instructions: "False criteria.", Criteria: map[string]any{"true": nil, "false": "No refund requested"}},
		}
	}
	questions := questionFixture()
	model := codexDecideModel(codexDecideResult(map[string]provider.DecisionAnswer{
		"topic":         {Type: "choice", Choice: "billing"},
		"severity":      {Type: "score", Score: ptrFloat(1.25)},
		"refund":        {Type: "boolean", Probability: ptrFloat(0.8)},
		"noCriteria":    {Type: "boolean", Probability: ptrFloat(0.5)},
		"emptyCriteria": {Type: "boolean", Probability: ptrFloat(0.5)},
		"nullCriteria":  {Type: "boolean", Probability: ptrFloat(0.5)},
		"falseCriteria": {Type: "boolean", Probability: ptrFloat(0.5)},
	}))
	trace := &mockDecideDispatchIntegration{}
	var start *DecideOnStartEvent
	var end *DecideOnEndEvent
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: "package", Questions: questions, Telemetry: codexDecideTelemetryFor(trace),
		OnStart: func(event DecideOnStartEvent) { start = &event },
		OnEnd:   func(event DecideOnEndEvent) { end = &event },
	})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if start == nil || end == nil || trace.decisionModelStart == nil || trace.decisionModelEnd == nil {
		t.Fatal("missing an expected lifecycle event")
	}
	if reflect.ValueOf(model.calls[0].Questions).Pointer() != reflect.ValueOf(questions).Pointer() {
		t.Error("provider did not receive the original questions map")
	}
	for label, got := range map[string]any{
		"model start": trace.decisionModelStart.Questions, "model end": trace.decisionModelEnd.Questions,
		"operation start": start.Questions, "operation end": end.Questions,
		"caller questions after Decide": questions,
	} {
		codexDecideEqual(t, label, got, questionFixture())
	}
}
