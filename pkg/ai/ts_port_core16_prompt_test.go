package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/prompt/standardize-prompt.test.ts and
// prepare-tool-choice.test.ts (ai@7.0.187).
//
// standardizePrompt has no standalone Go function: GenerateText runs the same
// checks and hands the standardized prompt to the model, so each case calls
// GenerateText with a mock model and reads the messages the model receives
// (TS: result.messages, with the instructions as the leading system message
// that convertToLanguageModelPrompt adds). Idiom differences: TS `prompt:
// [messages]` and `messages` are both Messages in Go; TS `instructions` is
// Instructions (*string) or InstructionMessages; `undefined` instructions is
// no leading system message.

func tsPC16Text(role types.MessageRole, text string) types.Message {
	return types.Message{Role: role, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// tsPC16ModelMessages runs GenerateText and returns the role/text pairs the
// model received.
func tsPC16ModelMessages(t *testing.T, opts GenerateTextOptions) ([][2]string, error) {
	t.Helper()
	model := &testutil.MockLanguageModel{}
	opts.Model = model
	if _, err := GenerateText(context.Background(), opts); err != nil {
		return nil, err
	}
	if len(model.GenerateCalls) != 1 {
		t.Fatalf("model called %d times, want 1", len(model.GenerateCalls))
	}
	var out [][2]string
	// A string instruction reaches the model as Prompt.System, ahead of the
	// messages (TS: the leading system message of the converted prompt).
	if system := model.GenerateCalls[0].Prompt.System; system != "" {
		out = append(out, [2]string{"system", system})
	}
	for _, m := range model.GenerateCalls[0].Prompt.Messages {
		text := ""
		for _, p := range m.Content {
			if tc, ok := p.(types.TextContent); ok {
				text += tc.Text
			}
		}
		out = append(out, [2]string{string(m.Role), text})
	}
	return out, nil
}

func TestTSPortCore16_StandardizePrompt(t *testing.T) {
	invalidPrompt := func(t *testing.T, err error) {
		t.Helper()
		var invalid *providererrors.InvalidPromptError
		if !errors.As(err, &invalid) {
			t.Fatalf("err = %v (%T), want an InvalidPromptError", err, err)
		}
	}
	system := tsPC16Text(types.RoleSystem, "INSTRUCTIONS")
	user := tsPC16Text(types.RoleUser, "Hello, world!")

	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should throw InvalidPromptError when messages contain a system message by default
	t.Run("should throw InvalidPromptError when messages contain a system message by default", func(t *testing.T) {
		_, err := tsPC16ModelMessages(t, GenerateTextOptions{Messages: []types.Message{system}})
		invalidPrompt(t, err)
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should throw InvalidPromptError when prompt messages contain a system message by default
	t.Run("should throw InvalidPromptError when prompt messages contain a system message by default", func(t *testing.T) {
		// TS `prompt: [messages]` is the same list as `messages` in Go (the
		// Prompt field is the text form), so the input is identical to the row above.
		_, err := tsPC16ModelMessages(t, GenerateTextOptions{Messages: []types.Message{system}})
		invalidPrompt(t, err)
	})
	want := [][2]string{{"system", "INSTRUCTIONS"}, {"user", "Hello, world!"}}
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should allow system messages in messages when allowSystemInMessages is true
	t.Run("should allow system messages in messages when allowSystemInMessages is true", func(t *testing.T) {
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{AllowSystemInMessages: true, Messages: []types.Message{system, user}})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("messages = %v, err = %v; want %v (instructions undefined: no extra leading system message)", got, err, want)
		}
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should allow system messages in prompt messages when allowSystemInMessages is true
	t.Run("should allow system messages in prompt messages when allowSystemInMessages is true", func(t *testing.T) {
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{AllowSystemMessages: true, Messages: []types.Message{system, user}})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("messages = %v, err = %v; want %v", got, err, want)
		}
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should throw InvalidPromptError when messages array is empty
	t.Run("should throw InvalidPromptError when messages array is empty", func(t *testing.T) {
		_, err := tsPC16ModelMessages(t, GenerateTextOptions{Messages: []types.Message{}})
		invalidPrompt(t, err)
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should support SystemModelMessage instructions
	t.Run("should support SystemModelMessage instructions", func(t *testing.T) {
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{InstructionMessages: []types.Message{system}, Prompt: "Hello, world!"})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("messages = %v, err = %v; want %v", got, err, want)
		}
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should support array of SystemModelMessage instructions
	t.Run("should support array of SystemModelMessage instructions", func(t *testing.T) {
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{
			InstructionMessages: []types.Message{system, tsPC16Text(types.RoleSystem, "INSTRUCTIONS 2")},
			Prompt:              "Hello, world!",
		})
		wantTwo := [][2]string{{"system", "INSTRUCTIONS"}, {"system", "INSTRUCTIONS 2"}, {"user", "Hello, world!"}}
		if err != nil || !reflect.DeepEqual(got, wantTwo) {
			t.Fatalf("messages = %v, err = %v; want %v", got, err, wantTwo)
		}
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should fall back to system when instructions is not defined
	t.Run("should fall back to system when instructions is not defined", func(t *testing.T) {
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{System: "SYSTEM", Prompt: "Hello, world!"})
		wantSystem := [][2]string{{"system", "SYSTEM"}, {"user", "Hello, world!"}}
		if err != nil || !reflect.DeepEqual(got, wantSystem) {
			t.Fatalf("messages = %v, err = %v; want %v", got, err, wantSystem)
		}
	})
	// TS: packages/ai/src/prompt/standardize-prompt.test.ts :: standardizePrompt > should prefer instructions over system
	t.Run("should prefer instructions over system", func(t *testing.T) {
		instructions := "INSTRUCTIONS"
		got, err := tsPC16ModelMessages(t, GenerateTextOptions{Instructions: &instructions, System: "SYSTEM", Prompt: "Hello, world!"})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("messages = %v, err = %v; want %v", got, err, want)
		}
	})
}

func TestTSPortCore16_PrepareToolChoice(t *testing.T) {
	// TS: packages/ai/src/prompt/prepare-tool-choice.test.ts :: prepareToolChoice > returns auto when tool choice is not provided
	t.Run("returns auto when tool choice is not provided", func(t *testing.T) {
		if got := preparedToolChoice(types.ToolChoice{}); !reflect.DeepEqual(got, types.ToolChoice{Type: "auto"}) {
			t.Errorf("got %+v, want {type: auto}", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tool-choice.test.ts :: prepareToolChoice > handles string tool choice: none
	t.Run("handles string tool choice: none", func(t *testing.T) {
		if got := preparedToolChoice(types.ToolChoice{Type: "none"}); !reflect.DeepEqual(got, types.ToolChoice{Type: "none"}) {
			t.Errorf("got %+v, want {type: none}", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tool-choice.test.ts :: prepareToolChoice > handles object tool choice
	t.Run("handles object tool choice", func(t *testing.T) {
		if got := preparedToolChoice(types.ToolChoice{Type: "tool", ToolName: "tool2"}); !reflect.DeepEqual(got, types.ToolChoice{Type: "tool", ToolName: "tool2"}) {
			t.Errorf("got %+v, want {type: tool, toolName: tool2}", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tool-choice.test.ts :: prepareToolChoice > handles string tool choice: auto
	t.Run("handles string tool choice: auto", func(t *testing.T) {
		if got := preparedToolChoice(types.ToolChoice{Type: "auto"}); !reflect.DeepEqual(got, types.ToolChoice{Type: "auto"}) {
			t.Errorf("got %+v, want {type: auto}", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tool-choice.test.ts :: prepareToolChoice > handles string tool choice: required
	t.Run("handles string tool choice: required", func(t *testing.T) {
		if got := preparedToolChoice(types.ToolChoice{Type: "required"}); !reflect.DeepEqual(got, types.ToolChoice{Type: "required"}) {
			t.Errorf("got %+v, want {type: required}", got)
		}
	})
}
