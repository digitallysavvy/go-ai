package anthropic

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Ports of packages/anthropic/src/convert-to-anthropic-prompt.test.ts, using
// prompt.ConvertToAnthropicPrompt.
// Expected values are the TS fixtures with `undefined` fields removed (an
// absent key in the Go maps). Go idiom: warnings is the result's Warnings
// slice; the TS toolNameMapping default is a nil ToProviderToolName.

var ephemeral = map[string]interface{}{"type": "ephemeral"}

func anthropicOpt(kv ...interface{}) map[string]interface{} {
	inner := map[string]interface{}{}
	for i := 0; i+1 < len(kv); i += 2 {
		inner[kv[i].(string)] = kv[i+1]
	}
	return map[string]interface{}{"anthropic": inner}
}

// assertJSONEqual compares got (as JSON) with the wanted JSON text.
func assertJSONEqual(t *testing.T, label string, got interface{}, wantJSON string) {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal: %v", label, err)
	}
	var gotV, wantV interface{}
	_ = json.Unmarshal(gb, &gotV)
	if err := json.Unmarshal([]byte(wantJSON), &wantV); err != nil {
		t.Fatalf("%s: bad want JSON: %v", label, err)
	}
	if !reflect.DeepEqual(gotV, wantV) {
		t.Errorf("%s mismatch\n got: %s\nwant: %s", label, gb, wantJSON)
	}
}

func tsAnthropicConvert(t *testing.T, msgs []types.Message, opts prompt.AnthropicPromptOptions) *prompt.AnthropicPrompt {
	t.Helper()
	res, err := prompt.ConvertToAnthropicPrompt(msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var tsForeignNamespaces = []string{"google", "vertex", "googleVertex"}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: foreign provider history > preserves message cache control and trims prefill before empty %s text
func TestTSPortAnthropicPromptForeignEmptyTextKeepsMessageCacheControl(t *testing.T) {
	for _, ns := range tsForeignNamespaces {
		t.Run(ns, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{{
				Role: types.RoleAssistant, ProviderOptions: anthropicOpt("cacheControl", ephemeral),
				Content: []types.ContentPart{
					types.TextContent{Text: "Answer  "},
					types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
				},
			}}, prompt.AnthropicPromptOptions{})
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[{"type":"text","text":"Answer","cache_control":{"type":"ephemeral"}}]}]`)
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %v, want none", res.Warnings)
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: foreign provider history > omits empty %s signature text from assistant content
func TestTSPortAnthropicPromptForeignEmptySignatureTextOmitted(t *testing.T) {
	for _, ns := range tsForeignNamespaces {
		t.Run(ns, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{{
				Role: types.RoleAssistant,
				Content: []types.ContentPart{
					types.TextContent{Text: "A"},
					types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
					types.TextContent{Text: "B"},
				},
			}}, prompt.AnthropicPromptOptions{})
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[{"type":"text","text":"A"},{"type":"text","text":"B"}]}]`)
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: custom media conversion > converts the original file part and preserves %s cache control
func TestTSPortAnthropicPromptCustomMediaPreservesCacheControl(t *testing.T) {
	for _, location := range []string{"part", "message"} {
		t.Run(location, func(t *testing.T) {
			file := types.FileContent{
				MediaType: "video/mp4",
				FileData:  types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"custom": "video-id"}},
				ProviderOptions: map[string]interface{}{
					"custom": map[string]interface{}{"fps": 2},
				},
			}
			msg := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Describe."}, nil}}
			if location == "part" {
				file.ProviderOptions["anthropic"] = map[string]interface{}{"cacheControl": ephemeral}
			} else {
				msg.ProviderOptions = anthropicOpt("cacheControl", ephemeral)
			}
			msg.Content[1] = file
			var seen types.FileContent
			res := tsAnthropicConvert(t, []types.Message{msg}, prompt.AnthropicPromptOptions{
				SendReasoning: boolPtr(false),
				ConvertMediaPart: func(part types.FileContent) (map[string]interface{}, error) {
					seen = part
					return map[string]interface{}{"type": "video", "source": map[string]interface{}{"type": "url", "url": "https://example.com/video.mp4"}}, nil
				},
			})
			if seen.MediaType != "video/mp4" || seen.FileData.Reference["custom"] != "video-id" || seen.ProviderOptions["custom"] == nil {
				t.Errorf("converter received %+v, want the original file part", seen)
			}
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"user","content":[{"type":"text","text":"Describe."},{"type":"video","source":{"type":"url","url":"https://example.com/video.mp4"},"cache_control":{"type":"ephemeral"}}]}]`)
			if len(res.Betas) != 0 {
				t.Errorf("betas = %v, want none", res.Betas)
			}
		})
	}
}
