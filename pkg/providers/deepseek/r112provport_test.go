package deepseek

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS c7c8c49ea1 (refactor(deepseek): declare model capabilities per model ID):
// every row of deepseek-model-catalog.ts languageModelDefinitions (all four
// rows: thinkingByDefault true, assistantHistory true, reasoningEfforts low /
// high / max, which the request path does not read) and the unlisted-ID
// fallback (thinkingByDefault = id == deepseek-reasoner || assistantHistory,
// assistantHistory = id does not match the legacy alias / pre-V4 pattern)
// drive two things in the request path: whether thinking is on by default
// (temperature / topP are then dropped with a warning), and whether every
// assistant turn sends reasoning_content.
var r112provportDeepseekRows = []struct {
	id                    string
	listed                bool
	thinkingByDefault     bool
	assistantHistory      bool
	assistantHistoryNotes string
}{
	{"deepseek-flash", true, true, true, ""},
	{"deepseek-v4-flash", true, true, true, ""},
	{"deepseek-v4-pro", true, true, true, ""},
	{"deepseek-v4-flash-vision-exp", true, true, true, ""},
	// Unlisted: legacy aliases and pre-V4 IDs.
	{"deepseek-chat", false, false, false, "legacy alias"},
	{"deepseek-reasoner", false, true, false, "legacy alias that thinks by default"},
	{"deepseek-v1", false, false, false, ""},
	{"deepseek-v2", false, false, false, ""},
	{"deepseek-v3", false, false, false, ""},
	{"deepseek-v3.1", false, false, false, ""},
	{"deepseek-v3.1-terminus", false, false, false, ""},
	{"deepseek-v3:free", false, false, false, ""},
	{"deepseek/deepseek-chat", false, false, false, "provider-prefixed"},
	{"accounts/x/deepseek-reasoner", false, false, false, "only the exact id deepseek-reasoner thinks by default"},
	{"vendor.deepseek-v3.2", false, false, false, ""},
	// Unlisted: everything else inherits the current protocol.
	{"deepseek-v4", false, true, true, ""},
	{"deepseek-v4-flash-2026", false, true, true, ""},
	{"deepseek-future", false, true, true, ""},
	{"deepseek-chatty", false, true, true, "not an alias: no delimiter after chat"},
	{"deepseek-v30", false, true, true, "v30 is not v[1-3]"},
	{"deepseek-v10", false, true, true, ""},
	{"my-deepseek-v3", false, true, true, "no [/.] before deepseek"},
	{"other-model", false, true, true, ""},
	{"", false, true, true, ""},
}

func TestR112provportDeepseekThinkingByDefault(t *testing.T) {
	p := New(Config{APIKey: "test-key"})
	temp, topP := 0.7, 0.9
	for _, row := range r112provportDeepseekRows {
		t.Run(row.id, func(t *testing.T) {
			model := NewLanguageModel(p, row.id)
			body, warnings, err := model.buildRequestBodyWithWarnings(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"}, Temperature: &temp, TopP: &topP,
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := body["thinking"]; ok {
				t.Errorf("thinking sent without an option: %v", body["thinking"])
			}
			var got []string
			for _, w := range warnings {
				got = append(got, w.Feature)
			}
			if row.thinkingByDefault {
				if _, ok := body["temperature"]; ok {
					t.Errorf("temperature sent")
				}
				if _, ok := body["top_p"]; ok {
					t.Errorf("top_p sent")
				}
				if !reflect.DeepEqual(got, []string{"temperature", "topP"}) {
					t.Errorf("warnings = %v, want temperature, topP", got)
				}
			} else {
				if body["temperature"] != temp || body["top_p"] != topP {
					t.Errorf("temperature / top_p = %v / %v, want both sent", body["temperature"], body["top_p"])
				}
				if len(warnings) != 0 {
					t.Errorf("warnings = %v, want none", got)
				}
			}

			// Explicitly disabled thinking sends the sampling parameters for every id.
			body, warnings, err = model.buildRequestBodyWithWarnings(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"}, Temperature: &temp, TopP: &topP,
				ProviderOptions: map[string]interface{}{"deepseek": map[string]interface{}{"thinking": map[string]interface{}{"type": "disabled"}}},
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			if body["temperature"] != temp || body["top_p"] != topP || len(warnings) != 0 {
				t.Errorf("disabled: temperature %v top_p %v warnings %v", body["temperature"], body["top_p"], warnings)
			}

			// An explicit thinking option or top-level reasoning turns thinking
			// on for every id (the catalog cell is only the default).
			low := types.ReasoningLow
			body, _, err = model.buildRequestBodyWithWarnings(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"}, Temperature: &temp, Reasoning: &low,
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := body["temperature"]; ok {
				t.Errorf("reasoning low: temperature sent")
			}
			if th, _ := body["thinking"].(map[string]interface{}); th["type"] != "enabled" || body["reasoning_effort"] != "low" {
				t.Errorf("reasoning low: thinking %v effort %v", body["thinking"], body["reasoning_effort"])
			}
		})
	}
}

func TestR112provportDeepseekAssistantReasoningHistory(t *testing.T) {
	p := New(Config{APIKey: "test-key"})
	user := func(text string) types.Message {
		return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
	}
	assistant := func(parts ...types.ContentPart) types.Message {
		return types.Message{Role: types.RoleAssistant, Content: parts}
	}
	prompt := types.Prompt{Messages: []types.Message{
		user("one"),
		assistant(types.ReasoningContent{Text: "old thought"}, types.TextContent{Text: "old answer"}),
		user("two"),
		assistant(types.TextContent{Text: "plain answer"}),
		user("three"),
		assistant(types.ReasoningContent{Text: "last thought"}, types.TextContent{Text: "last answer"}),
	}}
	for _, row := range r112provportDeepseekRows {
		t.Run(row.id, func(t *testing.T) {
			body, _, err := NewLanguageModel(p, row.id).buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: prompt}, false)
			if err != nil {
				t.Fatal(err)
			}
			msgs := body["messages"].([]map[string]interface{})
			var assistants []map[string]interface{}
			for _, m := range msgs {
				if m["role"] == "assistant" {
					assistants = append(assistants, m)
				}
			}
			if len(assistants) != 3 {
				t.Fatalf("assistant messages = %d", len(assistants))
			}
			rc := func(i int) (interface{}, bool) { v, ok := assistants[i]["reasoning_content"]; return v, ok }
			if row.assistantHistory {
				// V4: every assistant turn sends reasoning_content, "" when it has none.
				if v, _ := rc(0); v != "old thought" {
					t.Errorf("turn 1 reasoning_content = %v", v)
				}
				if v, ok := rc(1); !ok || v != "" {
					t.Errorf("turn 2 reasoning_content = %v (present %v), want empty string", v, ok)
				}
			} else {
				// Before the last user message the reasoning is dropped and
				// no empty field is back-filled.
				if v, ok := rc(0); ok {
					t.Errorf("turn 1 reasoning_content = %v, want absent", v)
				}
				if v, ok := rc(1); ok {
					t.Errorf("turn 2 reasoning_content = %v, want absent", v)
				}
			}
			// After the last user message the reasoning always stays.
			if v, _ := rc(2); v != "last thought" {
				t.Errorf("last turn reasoning_content = %v", v)
			}
		})
	}
}
