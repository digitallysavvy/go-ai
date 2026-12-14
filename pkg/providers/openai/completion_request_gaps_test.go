package openai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestOpenAICompletionRequestSamplingAndHistory(t *testing.T) {
	var body map[string]interface{}
	p := New(Config{
		APIKey:  "test-key",
		BaseURL: "https://completion.example/v1",
		HTTPClient: &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/completions" {
				t.Fatalf("request = %s %s", r.Method, r.URL)
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"cmpl_test","created":1711363706,"model":"gpt-3.5-turbo-instruct","choices":[{"text":"OK","finish_reason":"stop"}]}`)),
			}, nil
		})},
	})
	model := NewCompletionModel(p, "gpt-3.5-turbo-instruct")
	topP, frequency, presence, seed := 0.75, 0.0, -0.5, 42
	result, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "First"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Previous "}, &types.TextContent{Text: "answer"}}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue"}}},
		}},
		TopP: &topP, FrequencyPenalty: &frequency, PresencePenalty: &presence, Seed: &seed,
		StopSequences: []string{"END"},
	})
	if err != nil || result == nil || result.Text != "OK" {
		t.Fatalf("DoGenerate = (%+v, %v)", result, err)
	}

	want := map[string]interface{}{
		"model":  "gpt-3.5-turbo-instruct",
		"prompt": "user:\nFirst\n\nassistant:\nPrevious answer\n\nuser:\nContinue\n\nassistant:\n",
		"stop":   []interface{}{"\nuser:", "END"},
		"top_p":  0.75, "frequency_penalty": 0.0, "presence_penalty": -0.5, "seed": float64(42),
	}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("request body = %#v, want %#v", body, want)
	}
}

func TestOpenAICompletionRejectsUnsupportedHistoryBeforeHTTP(t *testing.T) {
	p := New(Config{
		APIKey:  "test-key",
		BaseURL: "https://completion.example/v1",
		HTTPClient: &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected HTTP request %s %s", r.Method, r.URL)
			return nil, nil
		})},
	})
	model := NewCompletionModel(p, "gpt-3.5-turbo-instruct")
	for _, test := range []struct {
		name          string
		message       types.Message
		functionality string
	}{
		{"legacy assistant tool calls", types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "call_1", ToolName: "lookup"}}}, "tool-call messages"},
		{"assistant tool call content", types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_1", ToolName: "lookup"}}}, "tool-call messages"},
		{"tool message", types.Message{Role: types.RoleTool}, "tool messages"},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{test.message}}}
			result, err := model.DoGenerate(t.Context(), options)
			rejection, ok := errors.AsType[*providererrors.UnsupportedFunctionalityError](err)
			if result != nil || !ok || rejection.Functionality != test.functionality {
				t.Fatalf("DoGenerate = (%+v, %v), want unsupported %s", result, err, test.functionality)
			}
			stream, err := model.DoStream(t.Context(), options)
			rejection, ok = errors.AsType[*providererrors.UnsupportedFunctionalityError](err)
			if stream != nil || !ok || rejection.Functionality != test.functionality {
				t.Fatalf("DoStream = (%v, %v), want unsupported %s", stream, err, test.functionality)
			}
		})
	}
}
