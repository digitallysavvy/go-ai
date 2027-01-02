package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexTelemetryRequestStream struct {
	r87streamURLStream
	body interface{}
}

func (s codexTelemetryRequestStream) RequestBody() interface{} { return s.body }

// The diagnostic model-call end carries only a request URL. The integration
// receives both the URL and the body through ExecuteLanguageModelCall.
func TestTSPortCodexTelemetryRequestViews(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		for _, tc := range []struct {
			name, url, origin string
			body              interface{}
		}{
			{"credentials and path", codexTelemetryFakeSecret("https://user:", "password@model.example.test:8443/private?key=secret#fragment"), "https://model.example.test:8443", "keep"},
			{"malformed", "not a URL", "", "keep"},
			{"data", "data:text/plain,secret", "", "keep"},
			{"body only", "", "", "keep"},
			{"absent", "", "", nil},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				messages := codexTelemetryMessages(t, telemetry.DiagnosticEventOnLanguageModelCallEnd)
				one := int64(1)
				usage := types.Usage{InputTokens: &one, OutputTokens: &one, InputDetails: &types.InputTokenDetails{NoCacheTokens: &one}, OutputDetails: &types.OutputTokenDetails{TextTokens: &one}}
				original := types.GenerateResult{Text: "Hello", RawRequest: tc.body, RequestURL: tc.url, FinishReason: types.FinishReasonStop,
					RawFinishReason: "stop", Content: []types.ContentPart{types.TextContent{Text: "Hello"}}, Usage: usage}
				modelStream := codexTelemetryRequestStream{r87streamURLStream: r87streamURLStream{
					TextStream: testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeStreamStart},
						{Type: provider.ChunkTypeTextStart, ID: "text-1"},
						{Type: provider.ChunkTypeText, ID: "text-1", Text: "Hello"},
						{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: &original.Usage},
					}), url: tc.url,
				}, body: tc.body}
				model := &testutil.MockLanguageModel{
					DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) { return &original, nil },
					DoStreamFunc:   func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return modelStream, nil },
				}
				executor := &v060c6Executor{}
				settings := &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{executor}}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var text string
				if api == "generateText" {
					result, err := GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "Hello", Telemetry: settings})
					if err != nil {
						t.Fatal(err)
					}
					text = result.Text
				} else {
					result, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "Hello", Telemetry: settings})
					if err != nil {
						t.Fatal(err)
					}
					if err := result.ConsumeStream(); err != nil {
						t.Fatal(err)
					}
					text = result.Text()
				}
				if text != "Hello" || original.RawRequest != tc.body || original.RequestURL != tc.url || modelStream.RequestURL() != tc.url || modelStream.RequestBody() != tc.body {
					t.Fatal("caller text or the original model request changed")
				}
				executor.mu.Lock()
				defer executor.mu.Unlock()
				want := []string{v060c6JSON(tc.body) + " " + tc.origin}
				if !reflect.DeepEqual(executor.observed, want) {
					t.Error("integration did not observe one sanitized request and its original body")
				}
				published := messages()
				if len(published) != 1 || published[0].Event.(telemetry.LanguageModelCallEndEvent).RequestURL != tc.origin {
					t.Error("diagnostic channel did not publish one sanitized URL")
				}
			})
		}
	}
}

type codexTelemetryOpenAIRecorder struct {
	r90carryRecorder
}

func (r *codexTelemetryOpenAIRecorder) OnStepError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add(e)
}

func (r *codexTelemetryOpenAIRecorder) ExecuteLanguageModelCall(ctx context.Context, _ telemetry.LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	result, err := execute(ctx)
	if stream, ok := result.(provider.StreamRequestBody); ok {
		r.add(v060c6JSON(stream.RequestBody()))
	} else {
		r.add(v060c6JSON(result))
	}
	return result, err
}

// ProviderError exposes response metadata. The test exercises both APIs and
// statuses without assuming the error retains the outgoing request body.
func TestTSPortCodexTelemetryOpenAIRequestViews(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
			t.Run(fmt.Sprintf("%s/%d", api, status), func(t *testing.T) {
				codexTelemetryOpenAIRequestCase(t, api, status)
			})
		}
	}
}

func codexTelemetryOpenAIRequestCase(t *testing.T, api string, status int) {
	t.Helper()
	secret := codexTelemetryFakeSecret("test-domain-", "secret")
	domainSecret := map[string]interface{}{"domain": "example.com", "name": "KEY", "value": secret}
	python := openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{Container: map[string]interface{}{
		"networkPolicy": map[string]interface{}{"type": "allowlist", "allowedDomains": []interface{}{"example.com"}, "domainSecrets": []interface{}{domainSecret}},
	}})
	python.Name = "python"
	var mu sync.Mutex
	var requests, diagnostics []string
	unsubscribe := telemetry.SubscribeDiagnostic(func(_ context.Context, msg telemetry.DiagnosticMessage) error {
		mu.Lock()
		diagnostics = append(diagnostics, string(msg.Type)+" "+fmt.Sprintf("%+v", msg.Event))
		mu.Unlock()
		return nil
	})
	defer unsubscribe()

	transport := downloadRebindRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer func() { _ = req.Body.Close() }()
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		var body map[string]interface{}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
		mu.Lock()
		requests = append(requests, string(raw))
		mu.Unlock()
		headers := http.Header{"Content-Type": {"application/json"}, "Retry-After-Ms": {"0"}}
		payload := `{"error":{"message":"Unavailable"}}`
		if status == http.StatusOK {
			response := map[string]interface{}{
				"id": "response-1", "model": "gpt-4o", "created_at": 0, "output": []interface{}{}, "tools": body["tools"],
				"usage": map[string]interface{}{"input_tokens": 1, "output_tokens": 0, "total_tokens": 1},
			}
			payload = v060c6JSON(response)
			if body["stream"] == true {
				payload = "data: " + v060c6JSON(map[string]interface{}{"type": "response.completed", "response": response}) + "\n\n"
				headers.Set("Content-Type", "text/event-stream")
			}
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	base, err := openai.New(openai.Config{BaseURL: "https://example.com/v1", APIKey: codexTelemetryFakeSecret("test-", "key"),
		HTTPClient: &http.Client{Transport: transport}}).ResponsesModel("gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	model := middleware.WrapLanguageModel(base, []*middleware.LanguageModelMiddleware{{}}, nil, nil)
	recorder := &codexTelemetryOpenAIRecorder{}
	settings := &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{recorder}}
	include := &IncludeOptions{RequestBody: true, ResponseBody: true}
	maxRetries := 1
	var firstArgs map[string]interface{}
	var callbackMu sync.Mutex
	onCall := func(_ context.Context, event LanguageModelCallStartEvent) {
		callbackMu.Lock()
		defer callbackMu.Unlock()
		if len(event.Tools) == 1 && firstArgs == nil {
			firstArgs = event.Tools[0].ProviderArgs
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var applicationError error
	var text string
	var step types.StepResult
	if api == "generateText" {
		result, err := GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "Hello", Tools: []types.Tool{python}, Telemetry: settings,
			Include: include, MaxRetries: &maxRetries, OnLanguageModelCallStart: onCall})
		applicationError = err
		if err == nil {
			text, step = result.Text, result.Steps[len(result.Steps)-1]
		}
	} else {
		result, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "Hello", Tools: []types.Tool{python}, Telemetry: settings,
			Include: include, MaxRetries: &maxRetries, OnLanguageModelCallStart: onCall, OnError: func(context.Context, error) {}})
		applicationError = err
		if err == nil {
			for part := range result.Chunks() {
				if part.Type == provider.ChunkTypeError {
					applicationError = part.Err
				}
			}
			if status == http.StatusOK {
				text, step = result.Text(), result.FinalStep()
			}
		}
	}

	wantRequests := 1
	if status == http.StatusOK {
		if applicationError != nil || text != "" || !strings.Contains(v060c6JSON(step.Request.Body), secret) ||
			(api == "generateText" && !strings.Contains(v060c6JSON(step.Response.Body), secret)) {
			t.Error("successful application result should preserve request and applicable response body")
		}
	} else {
		wantRequests = 2
		var retry *providererrors.RetryError
		if !errors.As(applicationError, &retry) || len(retry.Errors) != 2 || !errors.Is(retry.LastError, retry.Errors[1]) {
			t.Errorf("application error = %v, want retry error with both failed attempts and last error", applicationError)
		}
	}
	callbackMu.Lock()
	defer callbackMu.Unlock()
	if reflect.ValueOf(firstArgs).Pointer() != reflect.ValueOf(python.ProviderArgs).Pointer() || domainSecret["value"] != secret {
		t.Error("application callback args or original domain secret changed")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != wantRequests {
		t.Errorf("provider received %d requests, want %d", len(requests), wantRequests)
	}
	for _, request := range requests {
		if !strings.Contains(request, secret) {
			t.Error("provider request lost the domain secret")
		}
	}
	for _, output := range []string{recorder.joined(), strings.Join(diagnostics, "\n")} {
		if strings.Contains(output, secret) || !strings.Contains(output, "[redacted]") {
			t.Error("telemetry did not expose only the redacted domain secret")
		}
	}
}
