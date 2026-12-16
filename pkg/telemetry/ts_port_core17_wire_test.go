package telemetry_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// External test package: the gateway and google providers import pkg/telemetry,
// so a test that runs a real provider call through the telemetry path cannot
// live in package telemetry.

type core17RoundTrip func(*http.Request) (*http.Response, error)

func (f core17RoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// core17Recorder keeps the step-end and step-start events as the integration
// receives them (after the redaction every Fire* applies).
type core17Recorder struct {
	telemetry.NoopTelemetryIntegration
	mu    sync.Mutex
	steps []telemetry.TelemetryStepEndEvent
	tools []telemetry.TelemetryStepStartEvent
}

func (r *core17Recorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, e)
}

func (r *core17Recorder) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools = append(r.tools, e)
	return ctx
}

func core17Settings(rec *core17Recorder) *telemetry.Settings {
	return &telemetry.Settings{IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(true), RecordOutputs: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}
}

func core17JSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// core17FakeSecret: Generated test fixture, not a credential. Built from
// parts so that no source literal matches a token pattern.
func core17FakeSecret(prefix, body string) string { return prefix + body }

// TS: packages/gateway/src/gateway-byok-telemetry.test.ts :: Gateway BYOK telemetry redaction > redacts the request body metadata of a generate call
func TestTSPortCore17GatewayByokRequestBodyMetadataOfGenerate(t *testing.T) {
	byokSecret := core17FakeSecret("sk-", "byok-telemetry-secret")
	var wire map[string]interface{}
	client := &http.Client{Transport: core17RoundTrip(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Errorf("request body: %v", err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"content":[{"type":"text","text":"Hello"}],"finishReason":"stop","usage":{"inputTokens":{"total":1},"outputTokens":{"total":1}}}`))}, nil
	})}
	p, err := gateway.New(gateway.Config{APIKey: "test-token", BaseURL: "https://api.test.com", HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.LanguageModel("openai/gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	byok := map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": byokSecret}}}
	result, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}},
		ProviderOptions: map[string]interface{}{"gateway": map[string]interface{}{"byok": byok}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The Gateway receives the credentials unchanged.
	wireProviderOptions, _ := wire["providerOptions"].(map[string]interface{})
	if want := core17JSON(t, map[string]interface{}{"gateway": map[string]interface{}{"byok": byok}}); core17JSON(t, wireProviderOptions) != want {
		t.Fatalf("wire providerOptions = %s, want %s", core17JSON(t, wireProviderOptions), want)
	}
	// request.body keeps them too (application-facing value).
	if !strings.Contains(core17JSON(t, result.RawRequest), byokSecret) {
		t.Fatalf("request body lost the credential: %s", core17JSON(t, result.RawRequest))
	}

	// The telemetry view of request.body hides them.
	rec := &core17Recorder{}
	telemetry.FireOnStepEnd(context.Background(), telemetry.TelemetryStepEndEvent{
		Settings: core17Settings(rec), CallID: "c", Request: types.StepRequest{Body: result.RawRequest},
	})
	if len(rec.steps) != 1 {
		t.Fatalf("OnStepEnd calls = %d", len(rec.steps))
	}
	view := core17JSON(t, rec.steps[0].Request.Body)
	if strings.Contains(view, byokSecret) || !strings.Contains(view, "[redacted]") {
		t.Errorf("telemetry view = %s", view)
	}
	// The recorded value did not change the caller's body.
	if !strings.Contains(core17JSON(t, result.RawRequest), byokSecret) {
		t.Errorf("redaction modified the request body")
	}
}

// TS: packages/google/src/interactions/prepare-google-interactions-tools.test.ts :: prepareGoogleInteractionsTools > MCP server credentials > supplies telemetry redaction for configuration and wire bodies
func TestTSPortCore17GoogleMCPServerCredentialsTelemetryRedaction(t *testing.T) {
	args := map[string]interface{}{
		"name": "local-mcp",
		"url":  "https://example.com/mcp",
		"headers": map[string]interface{}{
			"Authorization": "test-secret",
			"X-Custom-Key":  "test-secret",
		},
		"allowedTools": []interface{}{"getWeather"},
	}
	originalArgs := core17JSON(t, args)
	tool := google.MCPServerTool(args)

	var wireBody []byte
	client := &http.Client{Transport: core17RoundTrip(func(r *http.Request) (*http.Response, error) {
		wireBody, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"id":"v1","status":"completed","steps":[],"usage":{"total_tokens":1}}`))}, nil
	})}
	model := google.NewInteractionsLanguageModel(google.New(google.Config{APIKey: "k", BaseURL: "https://api.test.com", HTTPClient: client}), google.ModelGemini25Flash)
	result, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(wireBody, &wire); err != nil {
		t.Fatal(err)
	}

	// Both the configuration (the tool's args) and the wire body carry the
	// credential, and their telemetry views differ from them only by
	// "test-secret" -> "[redacted]".
	rec := &core17Recorder{}
	set := core17Settings(rec)
	telemetry.FireOnStepStart(context.Background(), telemetry.TelemetryStepStartEvent{Settings: set, CallID: "c", StepTools: []types.Tool{tool}})
	telemetry.FireOnStepEnd(context.Background(), telemetry.TelemetryStepEndEvent{Settings: set, CallID: "c", Request: types.StepRequest{Body: result.RawRequest}})
	if len(rec.tools) != 1 || len(rec.tools[0].StepTools) != 1 || len(rec.steps) != 1 {
		t.Fatalf("events: tools %d, steps %d", len(rec.tools), len(rec.steps))
	}
	argsView := rec.tools[0].StepTools[0].ProviderArgs
	for name, pair := range map[string][2]interface{}{
		"tool args": {tool.ProviderArgs, argsView},
		"wire body": {result.RawRequest, rec.steps[0].Request.Body},
	} {
		original, view := core17JSON(t, pair[0]), core17JSON(t, pair[1])
		if !strings.Contains(original, "test-secret") {
			t.Errorf("%s: the value lost the credential: %s", name, original)
		}
		// Compared as decoded JSON: TS compares the strings, and a Go struct
		// writes its fields in declaration order where a redacted map is sorted.
		var gotView, wantView interface{}
		want := strings.ReplaceAll(original, "test-secret", "[redacted]")
		if json.Unmarshal([]byte(view), &gotView) != nil || json.Unmarshal([]byte(want), &wantView) != nil || !reflect.DeepEqual(gotView, wantView) {
			t.Errorf("%s: telemetry view\n got %s\nwant %s", name, view, want)
		}
	}

	// body.tools: the wire tool with its credentials (the request the provider sends).
	tools, _ := wire["tools"].([]interface{})
	wantTool := map[string]interface{}{
		"type": "mcp_server", "name": "local-mcp", "url": "https://example.com/mcp",
		"headers":       map[string]interface{}{"Authorization": "test-secret", "X-Custom-Key": "test-secret"},
		"allowed_tools": []interface{}{"getWeather"},
	}
	if len(tools) != 1 || !reflect.DeepEqual(tools[0], wantTool) {
		t.Errorf("wire tools = %s, want [%s]", core17JSON(t, tools), core17JSON(t, wantTool))
	}
	if core17JSON(t, args) != originalArgs {
		t.Errorf("tool args mutated: %s", core17JSON(t, args))
	}
}
