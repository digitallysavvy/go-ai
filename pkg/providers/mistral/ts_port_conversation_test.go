package mistral

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/mistral/src/mistral-conversation-language-model.test.ts.

// TS: packages/mistral/src/mistral-conversation-language-model.test.ts :: Mistral web search > %s forwards provider configuration and call options
func TestTSPortMistralConversationForwardsProviderConfigurationAndCallOptions(t *testing.T) {
	usage := `{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30,"connector_tokens":5,"connectors":{"web_search":1}}`
	answer := `{"type":"message.output","model":"mistral-small-latest","content":[{"type":"text","text":"Spain won."},{"type":"tool_reference","tool":"web_search","title":"Results","url":"https://example.com/results"}]}`
	for _, method := range []string{"doGenerate", "doStream"} {
		t.Run(method, func(t *testing.T) {
			body, contentType := `{"conversation_id":"conversation-1","outputs":[`+answer+`],"usage":`+usage+`}`, "application/json"
			if method == "doStream" {
				body, contentType = "data: "+`{"type":"conversation.response.done","usage":`+usage+`}`+"\n\n", "text/event-stream"
			}
			var gotURL, gotBody string
			var gotHeader http.Header
			var gotCtx interface{}
			client := &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				gotURL, gotBody, gotHeader, gotCtx = r.URL.String(), string(b), r.Header.Clone(), r.Context().Value(tsMSCtxKey{})
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}, "X-Response": []string{"response-value"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			model := New(Config{
				APIKey: "custom-api-key", BaseURL: "https://custom.example.com/v1/",
				Headers: map[string]string{"x-provider": "provider-value"}, HTTPClient: client,
			}).ConversationModel("mistral-small-latest")
			// TS abortSignal identity becomes a context value the transport reads.
			ctx := context.WithValue(context.Background(), tsMSCtxKey{}, "signal")
			opts := &provider.GenerateOptions{
				Prompt:  types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Who won?"}}}}},
				Tools:   []types.Tool{WebSearch()},
				Headers: map[string]string{"x-call": "call-value"},
			}
			var requestBody interface{}
			var responseHeader string
			if method == "doGenerate" {
				result, err := model.DoGenerate(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				if result.Text != "Spain won." || result.FinishReason != types.FinishReasonStop || result.RawFinishReason != "" {
					t.Errorf("result = %q %v raw=%q", result.Text, result.FinishReason, result.RawFinishReason)
				}
				requestBody, responseHeader = result.RawRequest, result.ResponseHeaders["x-response"]
				if responseHeader == "" {
					responseHeader = result.ResponseHeaders["X-Response"]
				}
			} else {
				stream, err := model.DoStream(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close() //nolint:errcheck
				chunks := drainConversation(t, stream)
				if len(chunks) == 0 || chunks[0].Type != provider.ChunkTypeStreamStart || len(chunks[0].Warnings) != 0 {
					t.Fatalf("first chunk = %+v", chunks)
				}
				if last := chunks[len(chunks)-1]; last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonStop {
					t.Errorf("last chunk = %+v", last)
				}
				if h, ok := stream.(provider.StreamResponseHeaders); ok {
					hs := h.ResponseHeaders()
					responseHeader = hs["x-response"]
					if responseHeader == "" {
						responseHeader = hs["X-Response"]
					}
				}
			}
			if gotURL != "https://custom.example.com/v1/conversations" {
				t.Errorf("url = %q", gotURL)
			}
			if gotCtx != "signal" {
				t.Errorf("the caller context did not reach the request")
			}
			if gotHeader.Get("Authorization") != "Bearer custom-api-key" || gotHeader.Get("x-provider") != "provider-value" || gotHeader.Get("x-call") != "call-value" {
				t.Errorf("headers = %v", gotHeader)
			}
			if responseHeader != "response-value" {
				t.Errorf("response header x-response = %q", responseHeader)
			}
			if method == "doGenerate" {
				// TS: JSON.parse(init.body) equals result.request.body.
				var sent interface{}
				if err := json.Unmarshal([]byte(gotBody), &sent); err != nil {
					t.Fatal(err)
				}
				want, _ := json.Marshal(requestBody)
				var wantV interface{}
				_ = json.Unmarshal(want, &wantV)
				if !reflect.DeepEqual(sent, wantV) {
					t.Errorf("request body = %s, result request = %s", gotBody, want)
				}
			}
		})
	}
}

// TS: packages/mistral/src/mistral-conversation-language-model.test.ts :: Mistral web search > exposes standard and premium provider-executed tools
func TestTSPortMistralConversationExposesProviderExecutedTools(t *testing.T) {
	// TS args: {} is an empty ProviderArgs here (nil map); toMatchObject
	// accepts an empty object, so the assertion is that no args are set.
	for _, c := range []struct {
		tool types.Tool
		id   string
	}{{WebSearch(), "mistral.web_search"}, {WebSearchPremium(), "mistral.web_search_premium"}} {
		if c.tool.Type != types.ToolTypeProviderDefined || c.tool.ProviderID != c.id || !c.tool.ProviderExecuted || len(c.tool.ProviderArgs) != 0 {
			t.Errorf("tool = %+v, want provider tool %s, provider executed, no args", c.tool, c.id)
		}
	}
}
