package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Class check for the tool-call fields (title, dynamic, invalid/error,
// providerExecuted, providerMetadata) on every path that carries a tool call.
// Expected values come from TS at cb13b44329, not from Go output:
//
//   - stream-language-model-call.ts: the title (and toolMetadata) of a
//     tool-input-start is `tool?.title`; parseToolCall gives the call
//     `title: tool?.title` (the model's own title is not kept; a
//     provider-executed dynamic call has none). The step content, toolCalls
//     and the UI tool-input-available/-error chunks carry the call's fields.
//   - to-response-messages.ts: the assistant tool-call part is exactly
//     {toolCallId, toolName, input, providerExecuted, providerOptions}; the
//     ToolCallPart prompt type has no title, dynamic, invalid or error, and an
//     invalid call replays an object input as is or {} otherwise.
//
// So a title on the response-message tool call is NOT a TS behaviour; this
// table pins the paths that carry it and the ones that must not.
type core19ToolCallView struct {
	title            string
	dynamic          bool
	invalid          bool
	hasError         bool
	providerExecuted bool
	hasProviderMeta  bool
}

func core19ViewOfContent(parts []types.ContentPart) (core19ToolCallView, bool) {
	for _, p := range parts {
		var c types.ToolCallContent
		switch v := p.(type) {
		case types.ToolCallContent:
			c = v
		case *types.ToolCallContent:
			c = *v
		default:
			continue
		}
		return core19ToolCallView{c.Title, c.Dynamic, c.Invalid, c.Error != nil, c.ProviderExecuted,
			len(c.ProviderMetadata) > 0 || len(c.ProviderOptions) > 0}, true
	}
	return core19ToolCallView{}, false
}

func core19ViewOfCall(c types.ToolCall) core19ToolCallView {
	return core19ToolCallView{c.Title, c.Dynamic, c.Invalid, c.Error != nil, c.ProviderExecuted, len(c.ProviderMetadata) > 0}
}

func core19ViewOfMessages(msgs []types.Message) (core19ToolCallView, bool) {
	for _, m := range msgs {
		if m.Role != types.RoleAssistant {
			continue
		}
		if v, ok := core19ViewOfContent(m.Content); ok {
			return v, true
		}
		if len(m.ToolCalls) > 0 {
			return core19ViewOfCall(m.ToolCalls[0]), true
		}
	}
	return core19ToolCallView{}, false
}

func TestTSPortCore19ToolCallFieldsPerPath(t *testing.T) {
	weather := types.Tool{Name: "weather", Title: "Weather", Parameters: map[string]interface{}{"type": "object"}}
	meta := map[string]interface{}{"p": map[string]interface{}{"k": "v"}}
	cases := []struct {
		name string
		call types.ToolCall
		// tool call carried by step content, toolCalls and the UI chunk
		want core19ToolCallView
		// the assistant response message part
		wantResponse core19ToolCallView
		uiType       string
		uiTitle      string
	}{
		{
			name:         "static",
			call:         types.ToolCall{ID: "c1", ToolName: "weather", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderMetadata: meta},
			want:         core19ToolCallView{title: "Weather", hasProviderMeta: true},
			wantResponse: core19ToolCallView{hasProviderMeta: true},
			uiType:       "tool-input-available", uiTitle: "Weather",
		},
		{
			name:         "invalid unknown tool",
			call:         types.ToolCall{ID: "c2", ToolName: "nope", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderMetadata: meta},
			want:         core19ToolCallView{dynamic: true, invalid: true, hasError: true, hasProviderMeta: true},
			wantResponse: core19ToolCallView{hasProviderMeta: true},
			uiType:       "tool-input-error",
		},
		{
			name:         "provider-executed dynamic",
			call:         types.ToolCall{ID: "c3", ToolName: "remote", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderExecuted: true, Dynamic: true, ProviderMetadata: meta},
			want:         core19ToolCallView{dynamic: true, providerExecuted: true, hasProviderMeta: true},
			wantResponse: core19ToolCallView{providerExecuted: true, hasProviderMeta: true},
			uiType:       "tool-input-available",
		},
	}
	for _, c := range cases {
		t.Run(c.name+"/GenerateText", func(t *testing.T) {
			res, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{c.call}}, nil
				}},
				Prompt: "x", Tools: []types.Tool{weather}, StopWhen: []StopCondition{StepCountIs(1)},
			})
			if err != nil {
				t.Fatal(err)
			}
			step := res.Steps[0]
			if got, ok := core19ViewOfContent(step.Content); !ok || got != c.want {
				t.Errorf("step content = %+v (found %v), want %+v", got, ok, c.want)
			}
			if len(step.ToolCalls) != 1 || core19ViewOfCall(step.ToolCalls[0]) != c.want {
				t.Errorf("step toolCalls = %+v, want %+v", step.ToolCalls, c.want)
			}
			if got, ok := core19ViewOfMessages(res.Response.Messages); !ok || got != c.wantResponse {
				t.Errorf("response message = %+v (found %v), want %+v", got, ok, c.wantResponse)
			}
		})
		t.Run(c.name+"/StreamText", func(t *testing.T) {
			chunks := []provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: c.call.ID, ToolName: c.call.ToolName, Title: c.call.Title, Arguments: c.call.Arguments, RawArguments: c.call.RawArguments, ProviderExecuted: c.call.ProviderExecuted, Dynamic: c.call.Dynamic, ProviderMetadata: c.call.ProviderMetadata}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_calls", Usage: r71streamUsage},
			}
			r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, chunks), Prompt: "x", Tools: []types.Tool{weather}, StopWhen: []StopCondition{StepCountIs(1)}})
			if err != nil {
				t.Fatal(err)
			}
			ui, errs := r.ToUIMessageStream(context.Background(), UIMessageStreamResultOptions{Tools: []types.Tool{weather}})
			var uiChunk UIMessageChunk
			for ch := range ui {
				if ch["type"] == c.uiType {
					uiChunk = ch
				}
			}
			for range errs {
			}
			steps := r.Steps()
			if len(steps) != 1 {
				t.Fatalf("steps = %d", len(steps))
			}
			if got, ok := core19ViewOfContent(steps[0].Content); !ok || got != c.want {
				t.Errorf("step content = %+v (found %v), want %+v", got, ok, c.want)
			}
			if len(steps[0].ToolCalls) != 1 || core19ViewOfCall(steps[0].ToolCalls[0]) != c.want {
				t.Errorf("step toolCalls = %+v, want %+v", steps[0].ToolCalls, c.want)
			}
			if got, ok := core19ViewOfMessages(r.ResponseMessages()); !ok || got != c.wantResponse {
				t.Errorf("response message = %+v (found %v), want %+v", got, ok, c.wantResponse)
			}
			if uiChunk == nil {
				t.Fatalf("no %s UI chunk", c.uiType)
			}
			if title, _ := uiChunk["title"].(string); title != c.uiTitle {
				t.Errorf("UI %s title = %q, want %q", c.uiType, title, c.uiTitle)
			}
			if _, has := uiChunk["providerMetadata"]; !has {
				t.Errorf("UI %s chunk lost providerMetadata: %v", c.uiType, uiChunk)
			}
			if pe, _ := uiChunk["providerExecuted"].(bool); pe != c.want.providerExecuted {
				t.Errorf("UI %s providerExecuted = %v, want %v", c.uiType, pe, c.want.providerExecuted)
			}
			if dyn, _ := uiChunk["dynamic"].(bool); dyn != c.want.dynamic {
				t.Errorf("UI %s dynamic = %v, want %v", c.uiType, dyn, c.want.dynamic)
			}
			if _, isErr := uiChunk["errorText"]; isErr != c.want.hasError {
				t.Errorf("UI %s errorText present = %v, want %v", c.uiType, isErr, c.want.hasError)
			}
		})
	}
}

// TS convertToModelMessages builds the assistant tool-call part from
// {toolCallId, toolName, input, providerExecuted, providerOptions:
// callProviderMetadata}: the UI part's title is not carried to the model.
func TestTSPortCore19UIPartToModelToolCallFields(t *testing.T) {
	yes := true
	msgs, err := ConvertToModelMessages(context.Background(), []UIMessage{{
		ID: "m", Role: "assistant",
		Parts: []UIMessagePart{&ToolUIPart{
			Type: "tool-weather", ToolCallID: "c1", State: ToolStateInputAvailable, Title: "Weather",
			Input: map[string]interface{}{"q": "x"}, ProviderExecuted: &yes,
			CallProviderMetadata: map[string]interface{}{"p": map[string]interface{}{"k": "v"}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := core19ViewOfMessages(msgs)
	want := core19ToolCallView{providerExecuted: true, hasProviderMeta: true}
	if !ok || got != want {
		raw, _ := json.Marshal(msgs)
		t.Fatalf("model tool call = %+v (found %v), want %+v; messages %s", got, ok, want, raw)
	}
}
