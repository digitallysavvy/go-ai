package acp

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS: packages/harness-acp/src/acp-harness.test.ts :: createACP > preserves supplied built-in definitions
func TestTSPortH4PreservesSuppliedBuiltinDefinitions(t *testing.T) {
	builtinTools := map[string]harness.BuiltinTool{
		"bash": harness.CommonTool(harness.BuiltinToolBash, harness.CommonToolOptions{
			NativeName:  "shell",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}, "required": []any{"command"}, "additionalProperties": false},
		}),
	}
	h, err := CreateACP(testSettings(func(s *Settings) { s.HarnessID = "codex-acp"; s.BuiltinTools = builtinTools }))
	if err != nil {
		t.Fatal(err)
	}
	// TS keeps the supplied object itself (toBe); Go copies the map so a later
	// change by the caller cannot change the harness, so the contents are
	// compared.
	if !reflect.DeepEqual(h.BuiltinTools(), builtinTools) {
		t.Errorf("BuiltinTools() = %+v, want the supplied definitions", h.BuiltinTools())
	}
	if got := h.BuiltinTools()["bash"].NativeName; got != "shell" {
		t.Errorf("bash.NativeName = %q, want shell", got)
	}
}

// TS: packages/harness-acp/src/v1/acp-v1-lifecycle.test.ts :: ACP prompt guidance lifecycle > applies guidance to a fresh session
func TestTSPortH4GuidanceFreshSession(t *testing.T) {
	applied := true
	if resolveInitialGuidanceApplied(false, &applied) {
		t.Error("a fresh session with a stored flag of true reports guidance as applied, want false")
	}
}

// TS: packages/harness-acp/src/v1/acp-v1-lifecycle.test.ts :: ACP prompt guidance lifecycle > does not reannounce guidance when a legacy resume state lacks the flag
func TestTSPortH4GuidanceLegacyResumeLacksFlag(t *testing.T) {
	if !resolveInitialGuidanceApplied(true, nil) {
		t.Error("a resume without the flag reports guidance as not applied, want true")
	}
}

// TS: packages/harness-acp/src/v1/acp-v1-lifecycle.test.ts :: ACP prompt guidance lifecycle > preserves an explicit resume guidance flag
func TestTSPortH4GuidanceExplicitResumeFlag(t *testing.T) {
	applied := false
	if resolveInitialGuidanceApplied(true, &applied) {
		t.Error("a resume with an explicit false reports guidance as applied, want false")
	}
}
