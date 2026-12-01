package gateway

import "testing"

// TS 7b2769c711: google/gemini-2.5-flash-batch, google/gemini-2.5-pro-batch,
// openai/gpt-image-1-mini and openai/gpt-image-1.5 leave the suggested lists
// and stay as deprecated constants so callers keep compiling; scaledown/toolcall
// and stepfun/step-5 are new language IDs.
func TestR112provportGatewayModelIDChanges(t *testing.T) {
	all := catalogs()
	has := func(kind, id string) bool {
		for _, v := range all[kind] {
			if v == id {
				return true
			}
		}
		return false
	}
	for _, c := range []struct{ kind, id, constant string }{
		{"language", "google/gemini-2.5-flash-batch", string(GatewayLanguageModelGoogleGemini25FlashBatch)},
		{"language", "google/gemini-2.5-pro-batch", string(GatewayLanguageModelGoogleGemini25ProBatch)},
		{"image", "openai/gpt-image-1-mini", string(GatewayImageModelOpenaiGptImage1Mini)},
		{"image", "openai/gpt-image-1.5", string(GatewayImageModelOpenaiGptImage15)},
	} {
		if c.constant != c.id {
			t.Errorf("deprecated constant = %q, want %q", c.constant, c.id)
		}
		if has(c.kind, c.id) {
			t.Errorf("%s catalog still lists removed %q", c.kind, c.id)
		}
	}
	for _, id := range []string{"scaledown/toolcall", "stepfun/step-5"} {
		if !has("language", id) {
			t.Errorf("language catalog is missing %q", id)
		}
	}
	if string(GatewayLanguageModelScaledownToolcall) != "scaledown/toolcall" || string(GatewayLanguageModelStepfunStep5) != "stepfun/step-5" {
		t.Error("new language constants have the wrong value")
	}
}
