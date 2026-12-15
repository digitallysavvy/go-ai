package openai

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Port of the startup-option cases of
// packages/openai/src/live/openai-live-session-config.test.ts. The WebRTC
// transport is TS-only in Go (buildOpenAILiveSessionConfig has no transport),
// so the three data-channel cases are proposed N/A.

func tsLiveOpenAIOptions(t *testing.T, optionsJSON string) map[string]interface{} {
	t.Helper()
	var options interface{}
	if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil {
		t.Fatal(err)
	}
	return map[string]interface{}{"openai": options}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > accepts client startup options %j
func TestTSPortLiveSessionConfigAcceptsClientStartupOptions(t *testing.T) {
	m := tsLiveModel()
	for _, optionsJSON := range []string{`{}`, `{"delegation":null}`, `{"delegation":{"type":"client"}}`} {
		po := tsLiveOpenAIOptions(t, optionsJSON)
		if _, err := parseOpenAILiveOptions(po); err != nil {
			t.Fatalf("%s: schema rejected: %v", optionsJSON, err)
		}
		raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-start", Config: provider.RealtimeSessionConfig{ProviderOptions: po}})
		if err != nil {
			t.Fatalf("%s: %v", optionsJSON, err)
		}
		got, _ := tsRTJSON(t, raw).(map[string]interface{})
		want := map[string]interface{}{"type": "session.start", "session": tsRTJSON(t, optionsJSON)}
		if !tsLiveSubset(got, want) {
			t.Fatalf("%s:\n got  %v\n want %v", optionsJSON, got, want)
		}
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > rejects Responses delegation before a socket send: %j
func TestTSPortLiveSessionConfigRejectsResponsesDelegation(t *testing.T) {
	m := tsLiveModel()
	for _, delegation := range []string{`{"type":"responses"}`, `{"type":"responses","responses":{"model":"test-model"}}`} {
		config := provider.RealtimeSessionConfig{ProviderOptions: tsLiveOpenAIOptions(t, `{"delegation":`+delegation+`}`)}
		if _, err := m.BuildSessionConfigForIntent(config, provider.RealtimeSessionIntentConversation); !providererrors.IsUnsupportedFunctionalityError(err) {
			t.Fatalf("%s: BuildSessionConfigForIntent err = %v, want UnsupportedFunctionalityError", delegation, err)
		}
		raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-start", Config: config})
		if err == nil || !regexp.MustCompile(`only client delegation is supported`).MatchString(err.Error()) {
			t.Fatalf("%s: SerializeClientEvent err = %v", delegation, err)
		}
		if len(raw) != 0 {
			t.Fatalf("%s: frame produced despite the error: %s", delegation, raw)
		}
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > rejects unsupported startup fields: %j
func TestTSPortLiveSessionConfigRejectsUnsupportedStartupFields(t *testing.T) {
	m := tsLiveModel()
	for _, optionsJSON := range []string{
		`{"client":{"dataChannel":{}}}`,
		`{"delegation":{"type":"client","client":{}}}`,
		`{"delegation":{"type":"client","responses":{}}}`,
		`{"tools":[]}`,
		`{"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://example.com/image.png"}]}]}`,
	} {
		if _, err := m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{ProviderOptions: tsLiveOpenAIOptions(t, optionsJSON)}, provider.RealtimeSessionIntentConversation); err == nil {
			t.Fatalf("%s: no error", optionsJSON)
		}
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > rejects every Live session update before sending: %j
func TestTSPortLiveSessionConfigRejectsEverySessionUpdate(t *testing.T) {
	m := tsLiveModel()
	instructions := "new instructions"
	for name, config := range map[string]provider.RealtimeSessionConfig{
		"empty":               {},
		"instructions":        {Instructions: &instructions},
		"delegation client":   {ProviderOptions: tsLiveOpenAIOptions(t, `{"delegation":{"type":"client"}}`)},
		"delegation null":     {ProviderOptions: tsLiveOpenAIOptions(t, `{"delegation":null}`)},
		"delegation response": {ProviderOptions: tsLiveOpenAIOptions(t, `{"delegation":{"type":"responses"}}`)},
	} {
		raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-update", Config: config})
		if err == nil || !regexp.MustCompile(`startup settings are immutable; use context-append`).MatchString(err.Error()) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if len(raw) != 0 {
			t.Fatalf("%s: frame produced despite the error: %s", name, raw)
		}
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > defaults context to thinking and validates OpenAI channel options
func TestTSPortLiveSessionConfigContextAppendDefaultsToThinking(t *testing.T) {
	m := tsLiveModel()
	raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "context-append", Content: "", DelegationID: nil})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"session.thinking.append","content":"","delegation_id":null}`
	if !reflect.DeepEqual(tsRTJSON(t, raw), tsRTJSON(t, want)) {
		t.Fatalf("wire = %s, want %s", raw, want)
	}
	if raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{
		Type: "context-append", Content: "context", DelegationID: nil,
		ProviderOptions: tsLiveOpenAIOptions(t, `{"channel":"invalid"}`),
	}); err == nil {
		t.Fatalf("invalid channel accepted: %s", raw)
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > rejects a transcription intent across connection and serialization helpers
func TestTSPortLiveModelRejectsTranscriptionIntent(t *testing.T) {
	m := tsLiveModel()
	notSupported := regexp.MustCompile(`not supported`)
	if _, err := m.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntentTranscription}); err == nil || !notSupported.MatchString(err.Error()) {
		t.Fatalf("GetServerConnection err = %v", err)
	}
	if _, err := m.SerializeClientEventForIntent(provider.RealtimeClientEvent{Type: "response-create"}, provider.RealtimeSessionIntentTranscription); err == nil || !notSupported.MatchString(err.Error()) {
		t.Fatalf("SerializeClientEventForIntent err = %v", err)
	}
	if _, err := m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{}, provider.RealtimeSessionIntentTranscription); err == nil || !notSupported.MatchString(err.Error()) {
		t.Fatalf("BuildSessionConfigForIntent err = %v", err)
	}
}
