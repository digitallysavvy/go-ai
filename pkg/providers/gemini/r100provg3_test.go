package gemini

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS parses providerOptions with z.object, which drops undeclared keys from
// nested objects; the request body carries only the declared keys.
func TestR100provg3NestedUnknownKeysStripped(t *testing.T) {
	opts := &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
		"thinkingConfig":  map[string]interface{}{"thinkingBudget": 100.0, "bogus": 1.0},
		"safetySettings":  []interface{}{map[string]interface{}{"category": "HARM_CATEGORY_HATE_SPEECH", "threshold": "OFF", "extra": true}},
		"imageConfig":     map[string]interface{}{"aspectRatio": "1:1", "x": 1.0, "imageOutputOptions": map[string]interface{}{"mimeType": "image/png", "y": 2.0}},
		"retrievalConfig": map[string]interface{}{"z": 1.0, "latLng": map[string]interface{}{"latitude": 1.0, "longitude": 2.0, "w": 3.0}},
	}}}
	body, _ := buildReq(t, makeTestModel("gemini-2.5-flash"), opts, false)
	gc := body["generationConfig"].(map[string]interface{})
	if got := jsonString(t, gc["thinkingConfig"]); got != `{"thinkingBudget":100}` {
		t.Errorf("thinkingConfig = %s", got)
	}
	if got := jsonString(t, body["safetySettings"]); got != `[{"category":"HARM_CATEGORY_HATE_SPEECH","threshold":"OFF"}]` {
		t.Errorf("safetySettings = %s", got)
	}
	if got := jsonString(t, gc["imageConfig"]); got != `{"aspectRatio":"1:1"}` {
		t.Errorf("imageConfig = %s", got)
	}
	vopts := &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"vertex": opts.ProviderOptions["google"]}}
	vbody, _ := buildReq(t, makeVertexTestModel("gemini-2.5-flash"), vopts, false)
	if got := jsonString(t, vbody["generationConfig"].(map[string]interface{})["imageConfig"]); got != `{"aspectRatio":"1:1","imageOutputOptions":{"mimeType":"image/png"}}` {
		t.Errorf("vertex imageConfig = %s", got)
	}
	if got := jsonString(t, body["toolConfig"]); got != `{"retrievalConfig":{"latLng":{"latitude":1,"longitude":2}}}` {
		t.Errorf("toolConfig = %s", got)
	}
}

func TestR100provg3CapabilitiesJSRegexpEdges(t *testing.T) {
	// U+017F does not fold to s in a JS /i regexp without the u flag.
	if GetModelCapabilities("gemini-robotics-er-1.5").SupportsGemini2Tools {
		t.Error("gemini-robotics-er-1.5 is pre-Gemini 2")
	}
	if !GetModelCapabilities("gemini-roboticſ-er-1.5").SupportsGemini2Tools {
		t.Error("U+017F must not match s")
	}
	// JS `.` stops at a line terminator, so the lookahead sees "-lite\\n-x".
	if got := minimumThinkingLevelForGemini3Model("gemini-3.7-flash-lite\n-x"); got != "low" {
		t.Errorf("flash-lite with newline = %q, want low", got)
	}
	if got := minimumThinkingLevelForGemini3Model("gemini-3.7-flash-lite-x"); got != "minimal" {
		t.Errorf("flash-lite-x = %q, want minimal", got)
	}
	if got := minimumThinkingLevelForGemini3Model("gemini-3.7-flashx"); got != "minimal" {
		t.Errorf("flashx = %q, want minimal", got)
	}
}

func TestR100provg3JSOffsetStringExponent(t *testing.T) {
	for in, want := range map[float64]string{1e-7: "1e-7", 1.5e-9: "1.5e-9", 1e-10: "1e-10", 1e21: "1e+21", 1.5e300: "1.5e+300", 0.000001: "0.000001", 2: "2"} {
		if got, _ := JSOffsetString(in); got != want {
			t.Errorf("String(%v) = %q, want %q", in, got, want)
		}
	}
}

const r100provg3EmptyFinish = `{"candidates":[{"content":{"parts":[{"text":"x"}],"role":"model"},"finishReason":""}],"promptFeedback":{"blockReason":"SAFETY"}}`

// TS `candidate.finishReason != null`: a present "" is a value, so the prompt
// is not blocked and the raw reason is "".
func TestR100provg3EmptyFinishReasonIsPresent(t *testing.T) {
	var resp Response
	if err := json.Unmarshal([]byte(r100provg3EmptyFinish), &resp); err != nil {
		t.Fatal(err)
	}
	res := makeTestModel("gemini-2.0-flash").convertResponse(resp, nil)
	if res.FinishReason != types.FinishReasonOther || res.RawFinishReason != "" {
		t.Errorf("generate: %v %q", res.FinishReason, res.RawFinishReason)
	}
	// A stream chunk with a present "" finishReason finishes as "other"; without
	// presence tracking the stream would end as interrupted.
	s := newTestStream(sseStream(`{"candidates":[{"content":{"parts":[{"text":"x"}],"role":"model"},"finishReason":""}]}`))
	defer s.Close() //nolint:errcheck
	var finish *provider.StreamChunk
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		if c.Type == provider.ChunkTypeFinish {
			finish = c
		}
	}
	if finish == nil || finish.FinishReason != types.FinishReasonOther {
		t.Errorf("stream finish = %+v", finish)
	}
}

// zod `.optional()` rejects null: a key present with a nil value fails, an
// absent key stays unset.
func TestR100provg3NilOptionValuesRejected(t *testing.T) {
	for name, opts := range map[string]map[string]interface{}{
		"top level":      {"cachedContent": nil},
		"thinkingConfig": {"thinkingConfig": map[string]interface{}{"thinkingBudget": nil}},
		"imageConfig":    {"imageConfig": map[string]interface{}{"aspectRatio": nil}},
		"imageOutput":    {"imageConfig": map[string]interface{}{"imageOutputOptions": map[string]interface{}{"mimeType": nil}}},
		"latLng":         {"retrievalConfig": map[string]interface{}{"latLng": map[string]interface{}{"latitude": nil, "longitude": 1.0}}},
	} {
		if err := checkLanguageModelOptions(opts); err == nil {
			t.Errorf("%s: nil value accepted", name)
		}
	}
	if err := checkLanguageModelOptions(map[string]interface{}{"thinkingConfig": map[string]interface{}{}}); err != nil {
		t.Errorf("absent keys: %v", err)
	}
}
