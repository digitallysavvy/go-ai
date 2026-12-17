package ai_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

// Shared driver for the openai-*-update / openai-additional-tools TS files:
// the TS createTestServer is an in-memory RoundTripper that records every
// request body and answers call n (0-based, TS callNumber) with respond(n).
// generate/stream run the same options through GenerateText or StreamText.

type tsp9bRecorder struct {
	mu      sync.Mutex
	respond func(call int, stream bool) []byte
	bodies  []map[string]interface{}
}

func (r *tsp9bRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	_ = req.Body.Close()
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	r.mu.Lock()
	n := len(r.bodies)
	r.bodies = append(r.bodies, body)
	r.mu.Unlock()
	stream, _ := body["stream"].(bool)
	ct := "application/json"
	if stream {
		ct = "text/event-stream"
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": []string{ct}},
		Body: io.NopCloser(strings.NewReader(string(r.respond(n, stream)))), Request: req}, nil
}

func (r *tsp9bRecorder) requests(t *testing.T) []map[string]interface{} {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]interface{}(nil), r.bodies...)
}

// tsp9bOpenAIResponse answers with the JSON body, or with the SSE events
// (each a JSON value) when the request streams.
func tsp9bOpenAIResponse(t *testing.T, stream bool, response interface{}, events ...interface{}) []byte {
	if !stream {
		return []byte(tsp9bJSONText(t, response))
	}
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + tsp9bJSONText(t, e) + "\n\n")
	}
	return []byte(b.String())
}

func tsp9bOpenAIModel(t *testing.T, rec *tsp9bRecorder, id string) provider.LanguageModel {
	t.Helper()
	m, err := openai.New(openai.Config{APIKey: "test-key", HTTPClient: &http.Client{Transport: rec}}).ResponsesModel(id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// tsp9bCall is the TS settings object shared by generateText and streamText.
type tsp9bCall struct {
	Model           provider.LanguageModel
	Messages        []types.Message
	Tools           []types.Tool
	ProviderOptions map[string]interface{}
	Output          interface{}
	StopWhen        []ai.StopCondition
	Reasoning       *types.ReasoningLevel
}

type tsp9bCallResult struct {
	Text             string
	Output           any
	Steps            []types.StepResult
	ResponseMessages []types.Message
	ResponseID       string
	ProviderMetadata interface{}
}

func tsp9bInvoke(t *testing.T, method string, c tsp9bCall) tsp9bCallResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	zero := 0
	if method == "generate" {
		r, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: c.Model, Messages: c.Messages, Tools: c.Tools, ProviderOptions: c.ProviderOptions,
			Output: c.Output, StopWhen: c.StopWhen, Reasoning: c.Reasoning, AllowSystemInMessages: true, MaxRetries: &zero})
		if err != nil {
			t.Fatalf("generateText: %v", err)
		}
		return tsp9bCallResult{Text: r.Text, Output: r.Output, Steps: r.Steps, ResponseMessages: r.ResponseMessages, ResponseID: r.Response.ID, ProviderMetadata: r.ProviderMetadata}
	}
	r, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: c.Model, Messages: c.Messages, Tools: c.Tools, ProviderOptions: c.ProviderOptions,
		Output: c.Output, StopWhen: c.StopWhen, Reasoning: c.Reasoning, AllowSystemInMessages: true, MaxRetries: &zero})
	if err != nil {
		t.Fatalf("streamText: %v", err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatalf("consumeStream: %v", err)
	}
	var md interface{}
	if raw := r.ProviderMetadata(); len(raw) > 0 {
		_ = json.Unmarshal(raw, &md)
	}
	return tsp9bCallResult{Text: r.Text(), Output: r.Output(), Steps: r.Steps(), ResponseMessages: r.ResponseMessages(), ResponseID: r.Response().ID, ProviderMetadata: md}
}

func tsp9bSystemUpdate(key string, value interface{}) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: ""}},
		ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{key: value}}}
}

func tsp9bText(role types.MessageRole, text string) types.Message {
	return types.Message{Role: role, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// tsp9bSame compares two values by their JSON form.
func tsp9bSame(t *testing.T, got, want interface{}) bool {
	t.Helper()
	return tsp9bJSONText(t, tsp9bDecode(t, tsp9bJSONText(t, got))) == tsp9bJSONText(t, tsp9bDecode(t, tsp9bJSONText(t, want)))
}

// TS: packages/ai/src/generate-text/openai-reasoning-effort-update.test.ts :: OpenAI positioned reasoning effort through %sText > preserves empty system controls and their positions through core normalization
func TestTSPortCore9b_OpenAIReasoningEffortUpdatePositions(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			response := tsp9bM("id", "resp_test", "created_at", 0, "model", "gpt-6-astra", "output", []interface{}{})
			rec := &tsp9bRecorder{respond: func(_ int, stream bool) []byte {
				if !stream {
					return tsp9bOpenAIResponse(t, false, response)
				}
				return []byte("data: " + tsp9bJSONText(t, tsp9bM("type", "response.completed", "response", response)) + "\n\ndata: [DONE]\n\n")
			}}
			low := types.ReasoningLow
			tsp9bInvoke(t, method, tsp9bCall{Model: tsp9bOpenAIModel(t, rec, "gpt-6-astra"), Reasoning: &low, Messages: []types.Message{
				tsp9bText(types.RoleUser, "First"), tsp9bText(types.RoleAssistant, "Answer"), tsp9bSystemUpdate("reasoningEffortUpdate", "high"),
				tsp9bText(types.RoleUser, "Second"), tsp9bText(types.RoleAssistant, "Answer"), tsp9bSystemUpdate("reasoningEffortUpdate", "low"),
				tsp9bText(types.RoleUser, "Third"),
			}})
			bodies := rec.requests(t)
			if len(bodies) != 1 {
				t.Fatalf("calls = %d, want 1", len(bodies))
			}
			user := func(s string) interface{} {
				return tsp9bM("role", "user", "content", []interface{}{tsp9bM("type", "input_text", "text", s)})
			}
			want := []interface{}{
				user("First"), tsp9bM("role", "assistant", "content", "Answer"),
				tsp9bM("type", "configuration_update", "reasoning", tsp9bM("effort", "high")),
				user("Second"), tsp9bM("role", "assistant", "content", "Answer"),
				tsp9bM("type", "configuration_update", "reasoning", tsp9bM("effort", "low")),
				user("Third"),
			}
			if !tsp9bSame(t, bodies[0]["input"], want) {
				t.Fatalf("input = %s\nwant %s", tsp9bJSONText(t, bodies[0]["input"]), tsp9bJSONText(t, want))
			}
			if r, _ := bodies[0]["reasoning"].(map[string]interface{}); r["effort"] != "low" {
				t.Fatalf("reasoning = %v, want effort low", bodies[0]["reasoning"])
			}
			stream, has := bodies[0]["stream"]
			if method == "stream" && stream != true || method == "generate" && has {
				t.Fatalf("stream = %v (present %v)", stream, has)
			}
		})
	}
}
