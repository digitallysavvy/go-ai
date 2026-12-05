package moonshot

import (
	"strings"
	"testing"
)

// Round 101: getUnlistedLanguageModelRow of moonshotai-model-catalog.ts (TS
// 45ddf7d244) is modelId.startsWith('moonshot-v1-') and nothing else: the
// prefix includes the dash, is case-sensitive and does not widen to the kimi
// names, so those IDs resolve to the unknown row.
func TestR101cataUnlistedModelIDs(t *testing.T) {
	source := r100provbTSSource(t, "packages/moonshotai/src/moonshotai-model-catalog.ts")
	if !strings.Contains(source, "modelId.startsWith('moonshot-v1-')") {
		t.Fatal("TS fallback condition changed: update getLanguageModelRow")
	}
	for id, want := range map[string]languageModelRow{
		"moonshot-v1-":          unlistedMoonshotV1Row,
		"moonshot-v1-new":       unlistedMoonshotV1Row,
		"moonshot-v1-8k-future": unlistedMoonshotV1Row,
		"moonshot-v1":           unknownModelRow,
		"moonshot-v1x":          unknownModelRow,
		"moonshot-v2-8k":        unknownModelRow,
		"Moonshot-V1-8k":        unknownModelRow,
		"xmoonshot-v1-8k":       unknownModelRow,
		"kimi-k2.5-preview":     unknownModelRow,
		"kimi-k3.1-pro-x":       unknownModelRow,
		"kimi-k2.7-code-x":      unknownModelRow,
		"":                      unknownModelRow,
		"moonshot-v1-8k-vision": unlistedMoonshotV1Row,
		"moonshot-v1-8k\n":      unlistedMoonshotV1Row,
		"moonshot-v1 -8k-x":     unknownModelRow,
	} {
		if got := getLanguageModelRow(id); got != want {
			t.Errorf("%q: %+v, want %+v", id, got, want)
		}
	}
	// The two fallback rows are the ones the callers read: a moonshot-v1 ID
	// accepts sampling and required tool choice and never reasons, an unknown
	// ID passes the reasoning settings through and has unknown dynamic tools.
	if r := unlistedMoonshotV1Row; !r.sampling || !r.requiredToolChoice || r.reasoning != reasoningControlNone || r.dynamicTools != capabilityNo {
		t.Errorf("unlisted moonshot-v1 row: %+v", r)
	}
	if r := unknownModelRow; !r.sampling || !r.requiredToolChoice || r.reasoning != reasoningControlUnknown || r.dynamicTools != capabilityUnknown {
		t.Errorf("unknown row: %+v", r)
	}
}
