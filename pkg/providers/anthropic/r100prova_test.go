package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const r100provaTextResponse = `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`

func r100provaTrailingSystemPrompt() types.Prompt {
	return types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
		{
			Role:    types.RoleSystem,
			Content: []types.ContentPart{types.TextContent{Text: "Be concise."}},
			ProviderOptions: map[string]interface{}{
				"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}},
			},
		},
	}}
}

func r100provaMarshal(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TS 55d9909f1c anthropic-language-model.test.ts:82 'keeps a later system
// message in messages with midConversationSystemMessages' (generate and
// stream, canonical and custom provider key).
func TestR100provaMidConversationSystemMessagesOption(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, key := range []string{"anthropic", "custom"} {
			s := r88provaNewServer(t, r100provaTextResponse, []string{
				`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-5","usage":{"input_tokens":1,"output_tokens":1}}}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			})
			m, err := New(Config{APIKey: "k", BaseURL: s.srv.URL, Name: "custom.messages"}).LanguageModel("claude-sonnet-4-5")
			if err != nil {
				t.Fatal(err)
			}
			opts := &provider.GenerateOptions{
				Prompt:          r100provaTrailingSystemPrompt(),
				ProviderOptions: map[string]interface{}{key: map[string]interface{}{"midConversationSystemMessages": true}},
			}
			if stream {
				ts, err := m.DoStream(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r88provaDrain(ts); err != nil {
					t.Fatal(err)
				}
			} else if _, err := m.DoGenerate(context.Background(), opts); err != nil {
				t.Fatal(err)
			}
			body := s.body(0)
			if _, ok := body["system"]; ok {
				t.Fatalf("stream=%v key=%s: system sent: %v", stream, key, body["system"])
			}
			if _, ok := body["midConversationSystemMessages"]; ok {
				t.Fatal("midConversationSystemMessages sent on the wire")
			}
			want := `[{"role":"user","content":[{"type":"text","text":"Hello"}]},{"role":"system","content":[{"type":"text","text":"Be concise.","cache_control":{"type":"ephemeral"}}]}]`
			var wantV, gotV interface{}
			_ = json.Unmarshal([]byte(want), &wantV)
			_ = json.Unmarshal([]byte(r100provaMarshal(body["messages"])), &gotV)
			if r100provaMarshal(gotV) != r100provaMarshal(wantV) {
				t.Fatalf("messages = %s", r100provaMarshal(body["messages"]))
			}
			if beta := s.headers[0].Get("anthropic-beta"); !strings.Contains(beta, "mid-conversation-system-2026-04-07") {
				t.Fatalf("anthropic-beta = %q", beta)
			}
		}
	}
}

// Default (option absent or false): the trailing system message is the
// top-level system prompt, as before.
func TestR100provaMidConversationSystemMessagesDefaultOff(t *testing.T) {
	for _, po := range []map[string]interface{}{nil, {"anthropic": map[string]interface{}{"midConversationSystemMessages": false}}} {
		s := r88provaNewServer(t, r100provaTextResponse, nil)
		_, err := r88provaModel(t, s, "claude-sonnet-4-5").DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: r100provaTrailingSystemPrompt(), ProviderOptions: po,
		})
		if err != nil {
			t.Fatal(err)
		}
		body := s.body(0)
		if got := r100provaMarshal(body["system"]); got != `[{"cache_control":{"type":"ephemeral"},"text":"Be concise.","type":"text"}]` {
			t.Fatalf("system = %s", got)
		}
		if got := r100provaMarshal(body["messages"]); got != `[{"content":[{"text":"Hello","type":"text"}],"role":"user"}]` {
			t.Fatalf("messages = %s", got)
		}
		if beta := s.headers[0].Get("anthropic-beta"); strings.Contains(beta, "mid-conversation-system") {
			t.Fatalf("anthropic-beta = %q", beta)
		}
	}
}

// The option is a boolean: any other value is an invalid provider option.
func TestR100provaMidConversationSystemMessagesRejectsNonBoolean(t *testing.T) {
	for _, v := range []interface{}{"true", 1, nil} {
		s := r88provaNewServer(t, r100provaTextResponse, nil)
		_, err := r88provaModel(t, s, "claude-sonnet-4-5").DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          r100provaTrailingSystemPrompt(),
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"midConversationSystemMessages": v}},
		})
		if err == nil {
			t.Fatalf("value %#v accepted", v)
		}
	}
}

// Every key of anthropicLanguageModelOptions is `.optional()` and none is
// nullish, so an explicit null fails the schema before a request is sent
// (the class of cr-r88-tools-to-prova 1, extended from the enum options to
// every key).
func TestR100provaNullOptionsRejected(t *testing.T) {
	for _, key := range anthropicNonNullableOptionKeys {
		s := r88provaNewServer(t, r100provaTextResponse, nil)
		_, err := r88provaModel(t, s, "claude-sonnet-4-5").DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{key: nil}},
		})
		var ae *providererrors.InvalidArgumentError
		if !errors.As(err, &ae) || len(s.bodies) != 0 {
			t.Fatalf("%s: err = %v, requests = %d", key, err, len(s.bodies))
		}
	}
}
