package anthropic

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r112provportRun sends one generate or stream request through a mock server
// and returns the request body and the warnings the call reported.
func r112provportRun(t *testing.T, modelID, mode string, opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning) {
	t.Helper()
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	defer s.srv.Close()
	m := r88provaModel(t, s, modelID)
	var warnings []types.Warning
	if mode == "generate" {
		res, err := m.DoGenerate(context.Background(), opts)
		if err != nil {
			t.Fatalf("%s %s: %v", modelID, mode, err)
		}
		warnings = res.Warnings
	} else {
		stream, err := m.DoStream(context.Background(), opts)
		if err != nil {
			t.Fatalf("%s %s: %v", modelID, mode, err)
		}
		parts, err := r88provaDrain(stream)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range parts {
			if p.Type == provider.ChunkTypeStreamStart {
				warnings = p.Warnings
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.bodies) != 1 {
		t.Fatalf("%s %s: %d requests", modelID, mode, len(s.bodies))
	}
	return s.bodies[0], warnings
}

// TS 13b242c3de: describe.each(opus-4-7, opus-4-8, opus-5, sonnet-5)
// '%s budget thinking' > it.each(generate, stream) 'converts rejected budget
// thinking to adaptive thinking for %s'.
func TestR112provportBudgetThinkingConvertedToAdaptive(t *testing.T) {
	for _, id := range []string{"claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-sonnet-5"} {
		for _, mode := range []string{"generate", "stream"} {
			t.Run(id+"/"+mode, func(t *testing.T) {
				body, warnings := r112provportRun(t, id, mode, &provider.GenerateOptions{
					Prompt: types.Prompt{Text: "hi"},
					ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{
						"thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 1024},
						"effort":   "high",
					}},
				})
				if got := body["thinking"]; !reflect.DeepEqual(got, map[string]interface{}{"type": "adaptive"}) {
					t.Errorf("thinking = %#v, want {type: adaptive}", got)
				}
				if got := body["output_config"]; !reflect.DeepEqual(got, map[string]interface{}{"effort": "high"}) {
					t.Errorf("output_config = %#v, want {effort: high}", got)
				}
				want := []types.Warning{{
					Type: "unsupported", Feature: "providerOptions.anthropic.thinking",
					Details: "budget-based thinking is not supported by " + id + ". Using adaptive thinking instead. Use 'effort' to control how much the model thinks.",
				}}
				if !reflect.DeepEqual(warnings, want) {
					t.Errorf("warnings = %#v, want %#v", warnings, want)
				}
			})
		}
	}
}

// TS 13b242c3de: describe.each(opus-4-5, opus-4-6, sonnet-4-6, haiku-4-5,
// sonnet-4-5) '%s conditional sampling' > it.each(temperature, top_p, top_k)
// 'forwards $parameter when thinking is disabled'. Go runs both call modes.
func TestR112provportConditionalSamplingForwardedWhenThinkingDisabled(t *testing.T) {
	temp, topP, topK := 0.3, 0.8, 20
	cases := []struct {
		param string
		set   func(*provider.GenerateOptions)
		want  interface{}
	}{
		{"temperature", func(o *provider.GenerateOptions) { o.Temperature = &temp }, 0.3},
		{"top_p", func(o *provider.GenerateOptions) { o.TopP = &topP }, 0.8},
		{"top_k", func(o *provider.GenerateOptions) { o.TopK = &topK }, float64(20)},
	}
	for _, id := range []string{"claude-opus-4-5", "claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5", "claude-sonnet-4-5"} {
		for _, tc := range cases {
			for _, mode := range []string{"generate", "stream"} {
				t.Run(id+"/"+tc.param+"/"+mode, func(t *testing.T) {
					opts := &provider.GenerateOptions{
						Prompt:          types.Prompt{Text: "hi"},
						ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"thinking": map[string]interface{}{"type": "disabled"}}},
					}
					tc.set(opts)
					body, warnings := r112provportRun(t, id, mode, opts)
					if body[tc.param] != tc.want {
						t.Errorf("%s = %#v, want %#v", tc.param, body[tc.param], tc.want)
					}
					if !reflect.DeepEqual(body["thinking"], map[string]interface{}{"type": "disabled"}) {
						t.Errorf("thinking = %#v", body["thinking"])
					}
					if len(warnings) != 0 {
						t.Errorf("warnings = %#v, want none", warnings)
					}
				})
			}
		}
	}
}

// TS 13b242c3de getModelCapabilities snapshots: opus-4-8, opus-4-7,
// sonnet-5, opus-5 now report rejectsBudgetThinking true, and listed IDs with
// a provider prefix (Bedrock, Vertex) follow the family rows.
func TestR112provportRejectsBudgetThinkingSnapshots(t *testing.T) {
	for _, id := range []string{"claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-5", "claude-opus-5"} {
		for _, p := range []string{"", "anthropic.", "us.anthropic."} {
			if !GetModelCapabilities(p + id).RejectsBudgetThinking {
				t.Errorf("%s: RejectsBudgetThinking = false, want true", p+id)
			}
		}
	}
	for _, id := range []string{"claude-opus-4-6", "claude-sonnet-4-6", "claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5", "claude-opus-4-1"} {
		if GetModelCapabilities(id).RejectsBudgetThinking {
			t.Errorf("%s: RejectsBudgetThinking = true, want false", id)
		}
	}
}
