package providerutils

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports packages/provider-utils/src/inject-json-instruction.test.ts. Schemas
// are json.RawMessage so the key order matches JSON.stringify of the TS
// literals (the map form sorts keys).

const tsInjectBasic = `{"type":"object","properties":{"name":{"type":"string"},"age":{"type":"number"}},"required":["name","age"]}`
const tsInjectMust = "You MUST answer with a JSON object that matches the JSON schema above."

func TestTSPortInjectJSONInstruction(t *testing.T) {
	basic := json.RawMessage(tsInjectBasic)
	var longProps []string
	for i := 0; i < 100; i++ {
		b, _ := json.Marshal(i)
		longProps = append(longProps, `"prop`+string(b)+`":{"type":"string"}`)
	}
	long := json.RawMessage(`{"type":"object","properties":{` + strings.Join(longProps, ",") + `}}`)
	nested := json.RawMessage(`{"type":"object","properties":{"person":{"type":"object","properties":{"name":{"type":"string"},"age":{"type":"number"},"address":{"type":"object","properties":{"street":{"type":"string"},"city":{"type":"string"}}}}}}}`)
	special := json.RawMessage(`{"type":"object","properties":{"special@property":{"type":"string"},"emoji😊":{"type":"string"}}}`)
	longPrompt := strings.Repeat("A", 1000)

	cases := []struct {
		name   string
		prompt string
		schema interface{}
		opts   InjectJSONInstructionOptions
		want   string
	}{
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle basic case with prompt and schema
		{"basic case with prompt and schema", "Generate a person", basic, InjectJSONInstructionOptions{}, "Generate a person\n\nJSON schema:\n" + tsInjectBasic + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle only prompt, no schema
		{"only prompt, no schema", "Generate a person", nil, InjectJSONInstructionOptions{}, "Generate a person\n\nYou MUST answer with JSON."},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle only schema, no prompt
		{"only schema, no prompt", "", basic, InjectJSONInstructionOptions{}, "JSON schema:\n" + tsInjectBasic + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle no prompt, no schema
		{"no prompt, no schema", "", nil, InjectJSONInstructionOptions{}, "You MUST answer with JSON."},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle custom schemaPrefix and schemaSuffix
		{"custom schemaPrefix and schemaSuffix", "Generate a person", basic, InjectJSONInstructionOptions{SchemaPrefix: "Custom prefix:", SchemaSuffix: "Custom suffix"}, "Generate a person\n\nCustom prefix:\n" + tsInjectBasic + "\nCustom suffix"},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle empty string prompt
		// TS: packages/ai/src/generate-object/inject-json-instruction.test.ts :: should handle empty string prompt
		{"empty string prompt", "", basic, InjectJSONInstructionOptions{}, "JSON schema:\n" + tsInjectBasic + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle empty object schema
		{"empty object schema", "Generate something", json.RawMessage(`{}`), InjectJSONInstructionOptions{}, "Generate something\n\nJSON schema:\n{}\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle complex nested schema
		{"complex nested schema", "Generate a complex person", nested, InjectJSONInstructionOptions{}, "Generate a complex person\n\nJSON schema:\n" + string(nested) + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle schema with special characters
		{"schema with special characters", "", special, InjectJSONInstructionOptions{}, "JSON schema:\n" + string(special) + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle very long prompt and schema
		{"very long prompt and schema", longPrompt, long, InjectJSONInstructionOptions{}, longPrompt + "\n\nJSON schema:\n" + string(long) + "\n" + tsInjectMust},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstruction > should handle undefined values for optional parameters
		// TS: packages/ai/src/generate-object/inject-json-instruction.test.ts :: should handle undefined values for optional parameters
		{"undefined values for optional parameters (Go zero values)", "", nil, InjectJSONInstructionOptions{}, "You MUST answer with JSON."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := InjectJSONInstructionSchema(tc.prompt, tc.schema, tc.opts); got != tc.want {
				t.Fatalf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func tsInjectText(s string) []types.ContentPart {
	return []types.ContentPart{types.TextContent{Text: s}}
}

func TestTSPortInjectJSONInstructionIntoMessages(t *testing.T) {
	basic := json.RawMessage(tsInjectBasic)
	sysWith := func(text string) types.Message {
		return types.Message{Role: types.RoleSystem, Content: tsInjectText(text)}
	}
	user := func(s string) types.Message { return types.Message{Role: types.RoleUser, Content: tsInjectText(s)} }
	asst := func(s string) types.Message {
		return types.Message{Role: types.RoleAssistant, Content: tsInjectText(s)}
	}
	schemaBlock := "JSON schema:\n" + tsInjectBasic + "\n" + tsInjectMust

	cases := []struct {
		name   string
		in     []types.Message
		schema interface{}
		opts   InjectJSONInstructionOptions
		want   []types.Message
	}{
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle basic case with prompt and schema
		{"basic case with prompt and schema", []types.Message{sysWith("Generate a person")}, basic, InjectJSONInstructionOptions{},
			[]types.Message{sysWith("Generate a person\n\n" + schemaBlock)}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle empty messages array
		{"empty messages array", []types.Message{}, basic, InjectJSONInstructionOptions{},
			[]types.Message{sysWith(schemaBlock)}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle messages without initial system message
		{"messages without initial system message", []types.Message{user("Hello"), asst("Hi there")}, basic, InjectJSONInstructionOptions{},
			[]types.Message{sysWith(schemaBlock), user("Hello"), asst("Hi there")}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle system message with empty content
		{"system message with empty content", []types.Message{sysWith(""), user("Generate data")}, basic, InjectJSONInstructionOptions{},
			[]types.Message{sysWith(schemaBlock), user("Generate data")}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should preserve all non-system messages
		{"preserve all non-system messages", []types.Message{sysWith("You are helpful"), user("Hello"), asst("Hi"), user("Generate person")}, basic, InjectJSONInstructionOptions{},
			[]types.Message{sysWith("You are helpful\n\n" + schemaBlock), user("Hello"), asst("Hi"), user("Generate person")}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle case with no schema
		{"case with no schema", []types.Message{sysWith("Generate data")}, nil, InjectJSONInstructionOptions{},
			[]types.Message{sysWith("Generate data\n\nYou MUST answer with JSON.")}},
		// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should handle custom schema prefix and suffix
		{"custom schema prefix and suffix", []types.Message{sysWith("Generate data")}, basic,
			InjectJSONInstructionOptions{SchemaPrefix: "Custom schema:", SchemaSuffix: "Follow this format exactly."},
			[]types.Message{sysWith("Generate data\n\nCustom schema:\n" + tsInjectBasic + "\nFollow this format exactly.")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InjectJSONInstructionIntoMessagesSchema(tc.in, tc.schema, tc.opts)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got\n%#v\nwant\n%#v", got, tc.want)
			}
		})
	}

	// TS: packages/provider-utils/src/inject-json-instruction.test.ts :: injectJsonInstructionIntoMessages > should not mutate the input messages array
	t.Run("does not mutate the input messages array", func(t *testing.T) {
		original := []types.Message{sysWith("Generate a person")}
		InjectJSONInstructionIntoMessagesSchema(original, basic, InjectJSONInstructionOptions{})
		if !reflect.DeepEqual(original, []types.Message{sysWith("Generate a person")}) {
			t.Fatalf("input mutated: %#v", original)
		}
	})
}
