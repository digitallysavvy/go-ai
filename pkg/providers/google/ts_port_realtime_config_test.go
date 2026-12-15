package google

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of the buildGoogleSessionConfig and serializeClientEvent cases of
// google-realtime-event-mapper.test.ts that the name-keyed replays do not
// credit. rtBuildConfig is buildGoogleSessionConfig(config, modelId).

func rtParse(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad JSON %s: %v", s, err)
	}
	return v
}

func rtWantEqual(t *testing.T, got interface{}, want string) {
	t.Helper()
	// normalise got through JSON so typed Go values compare as TS objects
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if g, w := rtParse(t, string(b)), rtParse(t, want); !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func rtBuildConfig(t *testing.T, configJSON, modelID string) map[string]interface{} {
	t.Helper()
	var cfg provider.RealtimeSessionConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		t.Fatal(err)
	}
	model := NewRealtimeModel(New(Config{APIKey: "k"}), modelID)
	b, err := json.Marshal(model.BuildSessionConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: buildGoogleSessionConfig > builds config with preserved local JSON Schema references
func TestTSPortRealtimeMapperSchemaRefs(t *testing.T) {
	tool := `{"type":"function","name":"formatDate","description":"Format a date","parameters":{"type":"object","properties":{"locale":{"$ref":"#/$defs/Locale"}},"required":["locale"],"$defs":{"Locale":{"type":"string","enum":["de","en"]}}}}`
	got := rtBuildConfig(t, `{"tools":[`+tool+`]}`, "gemini-2.0-flash")
	want := rtParse(t, `[{"functionDeclarations":[{"name":"formatDate","description":"Format a date","parametersJsonSchema":{"type":"object","properties":{"locale":{"$ref":"#/$defs/Locale"}},"required":["locale"],"$defs":{"Locale":{"type":"string","enum":["de","en"]}}}}]}]`)
	if !reflect.DeepEqual(got["tools"], want) {
		t.Fatalf("tools = %v, want %v", got["tools"], want)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: buildGoogleSessionConfig > adds the default thinkingLevel when thinkingConfig sets neither thinkingLevel nor thinkingBudget
func TestTSPortRealtimeMapperThinkingDefaultLevelAdded(t *testing.T) {
	for _, id := range []string{"gemini-3.8-live-extended-thinking", "models/gemini-3.8-live-extended-thinking"} {
		got := rtBuildConfig(t, `{"providerOptions":{"google":{"thinkingConfig":{"includeThoughts":true}}}}`, id)
		rtWantEqual(t, got["generationConfig"], `{"responseModalities":["AUDIO"],"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"low"}}`)
	}
	// TS also runs {thinkingLevel: undefined}; Go JSON has no undefined, so
	// that input is the same {} as the first one.
	for _, tc := range []string{`{}`, `{}`} {
		got := rtBuildConfig(t, `{"providerOptions":{"google":{"thinkingConfig":`+tc+`}}}`, "gemini-3.8-live-extended-thinking")
		rtWantEqual(t, got["generationConfig"], `{"responseModalities":["AUDIO"],"thinkingConfig":{"thinkingLevel":"low"}}`)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: buildGoogleSessionConfig > does not default thinkingConfig on Live models without background reasoning
func TestTSPortRealtimeMapperThinkingNoDefault(t *testing.T) {
	for _, id := range []string{"gemini-3.8-live", "gemini-3.1-flash-live-preview", "gemini-3.5-live-translate-preview"} {
		got := rtBuildConfig(t, `{"outputModalities":["audio"]}`, id)
		rtWantEqual(t, got["generationConfig"], `{"responseModalities":["AUDIO"]}`)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: buildGoogleSessionConfig > does not overwrite a raw generationConfig.thinkingConfig that sets thinkingLevel or thinkingBudget
func TestTSPortRealtimeMapperThinkingRawNotOverwritten(t *testing.T) {
	for _, tc := range []string{`{"thinkingLevel":"high"}`, `{"thinkingBudget":1024,"includeThoughts":true}`} {
		got := rtBuildConfig(t, `{"providerOptions":{"generationConfig":{"responseModalities":["AUDIO"],"thinkingConfig":`+tc+`}}}`, "gemini-3.8-live-extended-thinking")
		rtWantEqual(t, got["generationConfig"], `{"responseModalities":["AUDIO"],"thinkingConfig":`+tc+`}`)
	}
}

// TS: packages/google/src/realtime/google-realtime-event-mapper.test.ts :: GoogleRealtimeEventMapper > serializeClientEvent > wraps %s tool result so the response stays an object
func TestTSPortRealtimeMapperSerializeToolResultWrapped(t *testing.T) {
	for _, tc := range []struct {
		label, output, expected string
	}{
		{"a string", `"SEARCH_UNAVAILABLE"`, `{"output":"SEARCH_UNAVAILABLE"}`},
		{"a number", `42`, `{"output":42}`},
		{"an array", `["a","b"]`, `{"output":["a","b"]}`},
		{"null", `null`, `{"output":null}`},
		{"a boolean", `false`, `{"output":false}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			outJSON, _ := json.Marshal(tc.output) // the TS item.output is the JSON text
			ev := `{"type":"conversation-item-create","item":{"type":"function-call-output","callId":"call_1","name":"getWeather","output":` + string(outJSON) + `}}`
			var event provider.RealtimeClientEvent
			if err := json.Unmarshal([]byte(ev), &event); err != nil {
				t.Fatal(err)
			}
			model := NewRealtimeModel(New(Config{APIKey: "k"}), "model")
			raw, err := model.SerializeClientEvent(event)
			if err != nil {
				t.Fatal(err)
			}
			var got interface{}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			rtWantEqual(t, got, `{"toolResponse":{"functionResponses":[{"id":"call_1","name":"getWeather","response":`+tc.expected+`}]}}`)
		})
	}
}
