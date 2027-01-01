package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// naportsIntegration is a telemetry integration that records, at delivery
// time, every string reachable from what it receives, and wraps the
// language model call like the TS executeLanguageModelCall integration.
type naportsIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu       sync.Mutex
	recorded []string
	results  []interface{}
}

func (r *naportsIntegration) add(v interface{}) {
	w := naportsWalk(v)
	r.mu.Lock()
	r.recorded = append(r.recorded, w)
	r.mu.Unlock()
}

func (r *naportsIntegration) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.add(e)
	return ctx
}
func (r *naportsIntegration) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.add(e)
}
func (r *naportsIntegration) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) { r.add(e) }
func (r *naportsIntegration) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add(e)
}
func (r *naportsIntegration) OnStepError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add(e)
}

// ExecuteLanguageModelCall records what the integration is shown.
func (r *naportsIntegration) ExecuteLanguageModelCall(ctx context.Context, _ telemetry.LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	got, err := execute(ctx)
	if got != nil && err == nil {
		// A stream is shown through its methods only; the value behind the
		// interface is not reachable by an integration.
		if s, ok := got.(provider.TextStream); ok {
			var body interface{}
			if rb, ok := s.(provider.StreamRequestBody); ok {
				body = rb.RequestBody()
			}
			var url string
			if ru, ok := s.(provider.StreamRequestURL); ok {
				url = ru.RequestURL()
			}
			r.add([]interface{}{body, url})
			r.mu.Lock()
			r.results = append(r.results, []interface{}{body, url})
			r.mu.Unlock()
		} else if g, ok := got.(*types.GenerateResult); ok && g != nil {
			r.add(g)
			r.mu.Lock()
			r.results = append(r.results, []interface{}{g.RawRequest, g.RequestURL})
			r.mu.Unlock()
		}
	}
	if err != nil {
		r.add(err)
	}
	return got, err
}

func (r *naportsIntegration) joined() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.recorded, "\n")
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > %s request metadata > applies OpenAI redaction through middleware with HTTP %s
func TestTSPortNaportsOpenAIRequestRedactionReachesSubscribersRedacted(t *testing.T) {
	const secret = "test-domain-secret"
	for _, api := range []string{"generateText", "streamText"} {
		for _, status := range []int{200, 503} {
			api, status := api, status
			t.Run(api+"/"+http.StatusText(status), func(t *testing.T) {
				var mu sync.Mutex
				var sent []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					mu.Lock()
					sent = append(sent, string(raw))
					mu.Unlock()
					if status == 503 {
						w.Header().Set("Content-Type", "application/json")
						w.Header().Set("retry-after-ms", "0")
						w.WriteHeader(status)
						_, _ = io.WriteString(w, `{"error":{"message":"Unavailable"}}`)
						return
					}
					var body map[string]interface{}
					_ = json.Unmarshal(raw, &body)
					response := map[string]interface{}{
						"id": "response-1", "model": "gpt-4o", "created_at": 0, "output": []interface{}{},
						"tools": body["tools"],
						"usage": map[string]interface{}{"input_tokens": 1, "output_tokens": 0, "total_tokens": 1},
					}
					if body["stream"] == true {
						w.Header().Set("Content-Type", "text/event-stream")
						b, _ := json.Marshal(map[string]interface{}{"type": "response.completed", "response": response})
						_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(response)
				}))
				defer srv.Close()

				model, err := openai.New(openai.Config{APIKey: "test-key", BaseURL: srv.URL}).ResponsesModel("gpt-4o")
				if err != nil {
					t.Fatal(err)
				}
				domainSecrets := []interface{}{map[string]interface{}{"domain": "example.com", "name": "KEY", "value": secret}}
				python := openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{Container: map[string]interface{}{
					"networkPolicy": map[string]interface{}{"type": "allowlist", "allowedDomains": []interface{}{"example.com"}, "domainSecrets": domainSecrets},
				}})
				python.Name = "python"

				snapshot := naportsSubscribe(t)
				rec := &naportsIntegration{}
				var startMu sync.Mutex
				var callStartTools [][]types.Tool
				maxRetries := 1
				include := &IncludeOptions{RequestBody: true, ResponseBody: true}
				settings := &TelemetrySettings{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}
				onStart := func(_ context.Context, e LanguageModelCallStartEvent) {
					startMu.Lock()
					callStartTools = append(callStartTools, e.Tools)
					startMu.Unlock()
				}

				var appErr error
				if status == 200 {
					var stepReq, stepResp interface{}
					var text string
					if api == "generateText" {
						res, err := GenerateText(context.Background(), GenerateTextOptions{
							Model: model, Prompt: "Hello", Tools: []types.Tool{python}, MaxRetries: &maxRetries, Include: include,
							OnLanguageModelCallStart: onStart, Telemetry: settings,
						})
						if err != nil {
							t.Fatal(err)
						}
						text = res.Text
						last := res.Steps[len(res.Steps)-1]
						stepReq, stepResp = last.Request.Body, last.Response.Body
					} else {
						res, err := StreamText(context.Background(), StreamTextOptions{
							Model: model, Prompt: "Hello", Tools: []types.Tool{python}, MaxRetries: &maxRetries, Include: include,
							OnLanguageModelCallStart: onStart, Telemetry: settings,
						})
						if err != nil {
							t.Fatal(err)
						}
						if text, err = res.ReadAll(); err != nil {
							t.Fatal(err)
						}
						steps := res.Steps()
						last := steps[len(steps)-1]
						stepReq = last.Request.Body
					}
					if text != "" {
						t.Errorf("text = %q, want empty", text)
					}
					if b, _ := json.Marshal(stepReq); !strings.Contains(string(b), secret) {
						t.Errorf("the application's request body lost the secret: %s", b)
					}
					if api == "generateText" {
						if b, _ := json.Marshal(stepResp); !strings.Contains(string(b), secret) {
							t.Errorf("the application's response body lost the secret: %s", b)
						}
					}
				} else {
					if api == "generateText" {
						_, appErr = GenerateText(context.Background(), GenerateTextOptions{
							Model: model, Prompt: "Hello", Tools: []types.Tool{python}, MaxRetries: &maxRetries, Include: include,
							OnLanguageModelCallStart: onStart, Telemetry: settings,
						})
					} else {
						res, err := StreamText(context.Background(), StreamTextOptions{
							Model: model, Prompt: "Hello", Tools: []types.Tool{python}, MaxRetries: &maxRetries, Include: include,
							OnLanguageModelCallStart: onStart, Telemetry: settings, OnError: func(context.Context, error) {},
						})
						if err != nil {
							appErr = err
						} else {
							_, appErr = res.ReadAll()
						}
					}
					var retry *providererrors.RetryError
					if !errors.As(appErr, &retry) {
						t.Fatalf("application error = %v (%T), want a RetryError", appErr, appErr)
					}
					if len(retry.Errors) != 2 {
						t.Fatalf("retry errors = %d, want 2", len(retry.Errors))
					}
					if retry.LastError != retry.Errors[1] {
						t.Errorf("LastError is not the second attempt")
					}
					// TS also asserts that each attempt error still holds the
					// request body values (APICallError.requestBodyValues). The Go
					// API error carries no request body, so that assertion is not
					// made; see the report.
				}

				// Everything the subscribers and the integration saw.
				var seen []string
				for _, m := range snapshot() {
					seen = append(seen, m.Walked)
				}
				seen = append(seen, rec.joined())
				all := strings.Join(seen, "\n")
				if !strings.Contains(all, "[redacted]") {
					t.Errorf("nothing redacted in what telemetry saw:\n%s", all)
				}
				if strings.Contains(all, secret) {
					t.Errorf("telemetry saw the secret:\n%s", all)
				}
				if len(snapshot()) == 0 {
					t.Error("no diagnostic message published")
				}

				mu.Lock()
				wantSent := 1
				if status == 503 {
					wantSent = 2
				}
				if len(sent) != wantSent {
					t.Errorf("provider requests = %d, want %d", len(sent), wantSent)
				}
				for _, b := range sent {
					if !strings.Contains(b, secret) {
						t.Errorf("the provider request lost the secret: %s", b)
					}
				}
				mu.Unlock()

				startMu.Lock()
				defer startMu.Unlock()
				if len(callStartTools) == 0 || len(callStartTools[0]) == 0 {
					t.Fatal("the language model call start callback got no tools")
				}
				got := callStartTools[0][0].ProviderArgs
				if reflect.ValueOf(got).Pointer() != reflect.ValueOf(python.ProviderArgs).Pointer() {
					t.Error("the callback's tool args are not the caller's tool args")
				}
				if v := domainSecrets[0].(map[string]interface{})["value"]; v != secret {
					t.Errorf("the caller's domain secret was changed to %v", v)
				}
			})
		}
	}
}

// naportsRequestStream is a stream that reports the request it was opened
// with, as a provider's doStream result does.
type naportsRequestStream struct {
	*testutil.MockTextStream
	body interface{}
	url  string
}

func (s *naportsRequestStream) RequestBody() interface{} { return s.body }
func (s *naportsRequestStream) RequestURL() string       { return s.url }

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > %s request metadata > sanitizes $request before telemetry observes the provider result
func TestTSPortNaportsRequestSanitisedBeforeTelemetryObservesResult(t *testing.T) {
	const rawURL = "https://user:password@model.example.test:8443/private?key=secret#fragment"
	type reqCase struct {
		name         string
		body         interface{}
		url          string
		hasRequest   bool
		wantBody     interface{}
		wantURL      string
		mustNotShow  []string
		wantBodyNone bool
	}
	cases := []reqCase{
		{name: "credentials, path, query and fragment", body: "keep", url: rawURL, hasRequest: true, wantBody: "keep", wantURL: "https://model.example.test:8443",
			mustNotShow: []string{"user:password", "password", "/private", "key=secret", "#fragment"}},
		{name: "not a URL", body: "keep", url: "not a URL", hasRequest: true, wantBody: "keep", wantURL: "", mustNotShow: []string{"not a URL"}},
		{name: "data URL", body: "keep", url: "data:text/plain,secret", hasRequest: true, wantBody: "keep", wantURL: "", mustNotShow: []string{"data:text/plain,secret"}},
		{name: "no url", body: "keep", url: "", hasRequest: true, wantBody: "keep", wantURL: ""},
		{name: "no request", hasRequest: false, wantBodyNone: true},
	}
	usage := &types.Usage{}
	for _, api := range []string{"generateText", "streamText"} {
		for _, tc := range cases {
			api, tc := api, tc
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				snapshot := naportsSubscribe(t)
				rec := &naportsIntegration{}
				model := &testutil.MockLanguageModel{
					DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
						r := &types.GenerateResult{Text: "Hello", FinishReason: types.FinishReasonStop, Usage: *usage}
						if tc.hasRequest {
							r.RawRequest, r.RequestURL = tc.body, tc.url
						}
						return r, nil
					},
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
						ms := testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeText, Text: "Hello"},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: usage},
						})
						if !tc.hasRequest {
							return ms, nil
						}
						return &naportsRequestStream{MockTextStream: ms, body: tc.body, url: tc.url}, nil
					},
				}
				settings := &TelemetrySettings{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}
				var text string
				if api == "generateText" {
					res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "Hello", Telemetry: settings})
					if err != nil {
						t.Fatal(err)
					}
					text = res.Text
				} else {
					res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "Hello", Telemetry: settings})
					if err != nil {
						t.Fatal(err)
					}
					if text, err = res.ReadAll(); err != nil {
						t.Fatal(err)
					}
				}
				if text != "Hello" {
					t.Fatalf("text = %q", text)
				}

				// What the integration's wrapper is shown: one result, sanitised.
				rec.mu.Lock()
				results := append([]interface{}(nil), rec.results...)
				rec.mu.Unlock()
				wantResult := []interface{}{tc.wantBody, tc.wantURL}
				if tc.wantBodyNone {
					wantResult = []interface{}{nil, ""}
				}
				if len(results) != 1 || !reflect.DeepEqual(results[0], wantResult) {
					t.Errorf("integration saw %#v, want [%#v]", results, wantResult)
				}

				// What the diagnostic channel publishes at the end of the model call.
				ends := naportsOfType(snapshot(), telemetry.DiagnosticEventOnLanguageModelCallEnd)
				if len(ends) != 1 {
					t.Fatalf("language model call end messages = %d, want 1", len(ends))
				}
				ev, ok := ends[0].Event.(telemetry.LanguageModelCallEndEvent)
				if !ok {
					t.Fatalf("event is %T", ends[0].Event)
				}
				if ev.RequestURL != tc.wantURL {
					t.Errorf("published request URL = %q, want %q", ev.RequestURL, tc.wantURL)
				}
				var everything []string
				for _, m := range snapshot() {
					everything = append(everything, m.Walked)
				}
				everything = append(everything, rec.joined())
				joined := strings.Join(everything, "\n")
				for _, frag := range tc.mustNotShow {
					if strings.Contains(joined, frag) {
						t.Errorf("telemetry saw %q:\n%s", frag, joined)
					}
				}
			})
		}
	}
}
