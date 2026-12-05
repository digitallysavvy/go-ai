package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A typed nil member of a tool's providerOptions is a TS undefined: it is
// not sent (the tool's own options map is not modified).
func TestR103pbToolProviderOptionsDropTypedNilMembers(t *testing.T) {
	po := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": "x"}, "gone": (*GatewayProviderOptions)(nil), "gone2": []string(nil)}
	body := r102clsbCapture(t, func(p *Provider) error {
		m, _ := p.LanguageModel("openai/gpt-4o")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}},
			Tools:  []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}},
		})
		return err
	})
	tools, _ := body["tools"].([]interface{})
	if len(tools) != 1 {
		t.Fatalf("body = %v", body)
	}
	opts, _ := tools[0].(map[string]interface{})["providerOptions"].(map[string]interface{})
	if _, ok := opts["anthropic"]; !ok || len(opts) != 1 {
		t.Fatalf("tool providerOptions = %v, want only anthropic", opts)
	}
	// Only typed nil members: nothing to send.
	onlyNil := map[string]interface{}{"gone": (*GatewayProviderOptions)(nil)}
	body = r102clsbCapture(t, func(p *Provider) error {
		m, _ := p.LanguageModel("openai/gpt-4o")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}},
			Tools:  []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: onlyNil}},
		})
		return err
	})
	tools, _ = body["tools"].([]interface{})
	if len(tools) != 1 {
		t.Fatalf("body = %v", body)
	}
	if _, has := tools[0].(map[string]interface{})["providerOptions"]; has {
		t.Fatalf("tool providerOptions sent: %v", tools[0])
	}
}

func TestR103pbCustomToolResultBlockDropsTypedNilMembers(t *testing.T) {
	out, err := gatewayToolResultContentBlockMap(types.CustomContentBlock{ProviderOptions: map[string]interface{}{
		"p": map[string]interface{}{"type": "tool-reference"}, "gone": (*GatewayProviderOptions)(nil),
	}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "gone") {
		t.Fatalf("typed nil member sent: %s", b)
	}
}

func TestR103pbRealtimeContextAppendDropsTypedNilMembers(t *testing.T) {
	m := &RealtimeModel{}
	raw, err := m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "context-append", Content: "c", ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"channel": "thinking"}, "gone": (*GatewayProviderOptions)(nil),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "gone") {
		t.Fatalf("typed nil member sent: %s", raw)
	}
	raw, err = m.SerializeClientEvent(provider.RealtimeClientEvent{Type: "context-append", Content: "c", ProviderOptions: map[string]interface{}{"gone": []string(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "providerOptions") {
		t.Fatalf("empty providerOptions sent: %s", raw)
	}
}

// TS conditionalModelFallbackSchema and the condition schemas are strict
// objects: an undeclared key is an error, not dropped.
func TestR103pbModelFallbackObjectsAreStrict(t *testing.T) {
	for _, in := range []string{
		`{"model":"a/b","when":{"confidenceBelow":0.5},"extra":1}`,
		`{"model":"a/b","When":{"confidenceBelow":0.5}}`,
		`{"model":"a/b","when":{"confidenceBelow":0.5,"foo":1}}`,
		`{"model":"a/b","when":{"any":[{"confidenceBelow":0.5}],"all":[{"confidenceBelow":0.5}]}}`,
		`{"model":"a/b","when":{"atLeast":{"count":1,"conditions":[{"confidenceBelow":0.5}],"x":1}}}`,
	} {
		var f GatewayModelFallback
		if err := json.Unmarshal([]byte(in), &f); err == nil {
			t.Errorf("%s accepted: %+v", in, f)
		}
	}
	var f GatewayModelFallback
	if err := json.Unmarshal([]byte(`{"model":"a/b","when":{"atLeast":{"count":1,"conditions":[{"question":"q","probabilityBetween":[0.1,0.9]}]}}}`), &f); err != nil || f.When == nil || f.When.AtLeast == nil {
		t.Fatalf("valid fallback: %+v, %v", f, err)
	}
}

func TestR103pbSpeechStreamPartOptionsDropTypedNilMembers(t *testing.T) {
	server := newGatewayTranscriptionTestServer(t)
	defer server.close()
	model := newTestGatewaySpeechModel(t, server.ts.URL)
	result, err := model.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
		Text: newSpeechTestText(
			provider.SpeechStreamTextPart{Text: "world", ProviderOptions: map[string]interface{}{
				"elevenlabs": map[string]interface{}{"newTurn": true}, "gone": (*GatewayProviderOptions)(nil)}},
		),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Stream.Close() //nolint:errcheck
	server.waitForFrame(t, "speech-stream.text-done", 2*time.Second)
	for _, f := range server.frames() {
		if f["type"] != "speech-stream.text-delta" {
			continue
		}
		opts, _ := f["providerOptions"].(map[string]interface{})
		if _, ok := opts["elevenlabs"]; !ok || len(opts) != 1 {
			t.Fatalf("frame = %v, want only the elevenlabs member", f)
		}
	}
}
