package middleware

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core21Sys(text string, po map[string]interface{}) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: text}}, ProviderOptions: po}
}

func core21DIRun(t *testing.T, opts DefaultInstructionsOptions, params *provider.GenerateOptions) *provider.GenerateOptions {
	t.Helper()
	got, err := DefaultInstructionsMiddleware(opts).TransformParams(context.Background(), "generate", params, &testutil.MockLanguageModel{})
	if err != nil {
		t.Fatalf("TransformParams: %v", err)
	}
	return got
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should prepend string instructions when the prompt has no system message
func TestTSPortCore21DefaultInstructionsPrependString(t *testing.T) {
	// Go idiom: a string default is carried as Prompt.System (TS prepends a system message in the prompt).
	base := core21BaseParams()
	got := core21DIRun(t, DefaultInstructionsOptions{Instructions: "You are a helpful assistant."}, base)
	want := core21BaseParams()
	want.Prompt.System = "You are a helpful assistant."
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should preserve provider options on default instructions
func TestTSPortCore21DefaultInstructionsPreserveProviderOptions(t *testing.T) {
	po := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}
	got := core21DIRun(t, DefaultInstructionsOptions{InstructionMessages: []types.Message{core21Sys("You are a helpful assistant.", po)}}, core21BaseParams())
	if !reflect.DeepEqual(got.Prompt.Messages[0], core21Sys("You are a helpful assistant.", po)) {
		t.Fatalf("first message = %#v", got.Prompt.Messages[0])
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should prepend multiple default instruction messages in order
func TestTSPortCore21DefaultInstructionsPrependMultiple(t *testing.T) {
	got := core21DIRun(t, DefaultInstructionsOptions{InstructionMessages: []types.Message{
		core21Sys("You are a helpful assistant.", nil), core21Sys("Answer concisely.", nil),
	}}, core21BaseParams())
	want := append([]types.Message{core21Sys("You are a helpful assistant.", nil), core21Sys("Answer concisely.", nil)}, core21BaseParams().Prompt.Messages...)
	if !reflect.DeepEqual(got.Prompt.Messages, want) {
		t.Fatalf("messages = %#v, want %#v", got.Prompt.Messages, want)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should let call-level instructions take precedence
func TestTSPortCore21DefaultInstructionsCallLevelPrecedence(t *testing.T) {
	params := core21BaseParams()
	callLevel := core21Sys("Call-level instructions", map[string]interface{}{"openai": map[string]interface{}{"promptCacheKey": "call-level"}})
	params.Prompt.Messages = append([]types.Message{callLevel}, params.Prompt.Messages...)
	before := append([]types.Message(nil), params.Prompt.Messages...)
	got := core21DIRun(t, DefaultInstructionsOptions{Instructions: "Default instructions"}, params)
	if got != params {
		t.Fatalf("result is not the same params object")
	}
	if !reflect.DeepEqual(got.Prompt.Messages, before) {
		t.Fatalf("prompt = %#v, want %#v", got.Prompt.Messages, before)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should not add defaults when a system message appears later in the prompt
func TestTSPortCore21DefaultInstructionsLaterSystemMessage(t *testing.T) {
	params := core21BaseParams()
	params.Prompt.Messages = append(params.Prompt.Messages, core21Sys("Trusted conversation instructions", nil))
	got := core21DIRun(t, DefaultInstructionsOptions{Instructions: "Default instructions"}, params)
	if got != params {
		t.Fatalf("result is not the same params object")
	}
	if got.Prompt.System != "" {
		t.Fatalf("default added: System = %q", got.Prompt.System)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should preserve other call parameters
func TestTSPortCore21DefaultInstructionsPreserveOtherParams(t *testing.T) {
	params := core21BaseParams()
	params.Temperature = core21F(0.5)
	params.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{"store": false}}
	got := core21DIRun(t, DefaultInstructionsOptions{Instructions: "Default instructions"}, params)
	want := core21BaseParams()
	want.Temperature = core21F(0.5)
	want.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{"store": false}}
	want.Prompt.System = "Default instructions"
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > transformParams > should leave the parameters unchanged for an empty instructions array
func TestTSPortCore21DefaultInstructionsEmptyArray(t *testing.T) {
	params := core21BaseParams()
	got := core21DIRun(t, DefaultInstructionsOptions{InstructionMessages: []types.Message{}}, params)
	if got != params {
		t.Fatalf("result is not the same params object")
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > wrapped model > should apply defaults to generate and stream calls without mutating the input
func TestTSPortCore21DefaultInstructionsGenerateAndStreamNoMutation(t *testing.T) {
	model := &testutil.MockLanguageModel{}
	wrapped := WrapLanguageModel(model, []*LanguageModelMiddleware{
		DefaultInstructionsMiddleware(DefaultInstructionsOptions{Instructions: "Default instructions"}),
	}, nil, nil)
	params := core21BaseParams()
	if _, err := wrapped.DoGenerate(context.Background(), params); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if s, err := wrapped.DoStream(context.Background(), params); err != nil {
		t.Fatalf("DoStream: %v", err)
	} else if s != nil {
		_ = s.Close()
	}
	wantMsgs := core21BaseParams().Prompt.Messages
	if len(model.GenerateCalls) != 1 || len(model.StreamCalls) != 1 {
		t.Fatalf("calls: generate %d stream %d", len(model.GenerateCalls), len(model.StreamCalls))
	}
	for name, c := range map[string]*provider.GenerateOptions{"generate": model.GenerateCalls[0], "stream": model.StreamCalls[0]} {
		if c.Prompt.System != "Default instructions" || !reflect.DeepEqual(c.Prompt.Messages, wantMsgs) {
			t.Fatalf("%s prompt = %#v", name, c.Prompt)
		}
	}
	if !reflect.DeepEqual(params, core21BaseParams()) {
		t.Fatalf("input mutated: %#v", params)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > wrapped model > should respect system messages added by an earlier middleware
func TestTSPortCore21DefaultInstructionsEarlierMiddlewareSystem(t *testing.T) {
	model := &testutil.MockLanguageModel{}
	earlier := &LanguageModelMiddleware{
		TransformParams: func(_ context.Context, _ string, p *provider.GenerateOptions, _ provider.LanguageModel) (*provider.GenerateOptions, error) {
			c := *p
			c.Prompt.Messages = append([]types.Message{core21Sys("Earlier middleware instructions", nil)}, p.Prompt.Messages...)
			return &c, nil
		},
	}
	wrapped := WrapLanguageModel(model, []*LanguageModelMiddleware{
		earlier,
		DefaultInstructionsMiddleware(DefaultInstructionsOptions{Instructions: "Default instructions"}),
	}, nil, nil)
	if _, err := wrapped.DoGenerate(context.Background(), core21BaseParams()); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	want := append([]types.Message{core21Sys("Earlier middleware instructions", nil)}, core21BaseParams().Prompt.Messages...)
	got := model.GenerateCalls[0].Prompt
	if got.System != "" || !reflect.DeepEqual(got.Messages, want) {
		t.Fatalf("prompt = %#v, want messages %#v and no System", got, want)
	}
}

// TS: packages/ai/src/middleware/default-instructions-middleware.test.ts :: defaultInstructionsMiddleware > wrapped model > should apply defaults once on repeated calls
func TestTSPortCore21DefaultInstructionsRepeatedCalls(t *testing.T) {
	model := &testutil.MockLanguageModel{}
	wrapped := WrapLanguageModel(model, []*LanguageModelMiddleware{
		DefaultInstructionsMiddleware(DefaultInstructionsOptions{Instructions: "Default instructions"}),
	}, nil, nil)
	params := core21BaseParams()
	for i := 0; i < 2; i++ {
		if _, err := wrapped.DoGenerate(context.Background(), params); err != nil {
			t.Fatalf("DoGenerate: %v", err)
		}
	}
	if len(model.GenerateCalls) != 2 {
		t.Fatalf("calls = %d, want 2", len(model.GenerateCalls))
	}
	for i, c := range model.GenerateCalls {
		if c.Prompt.System != "Default instructions" || !reflect.DeepEqual(c.Prompt.Messages, core21BaseParams().Prompt.Messages) {
			t.Fatalf("call %d prompt = %#v", i, c.Prompt)
		}
	}
}
