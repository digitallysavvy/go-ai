package providerutils

import "testing"

// The v0.5 option spellings are not read since round 103, so they neither
// warn nor reach the request (TS strips them).
func TestR87provbDeprecatedOptionWarningsDeterministic(t *testing.T) {
	opts := map[string]interface{}{"reasoning-effort": "low", "text-verbosity": "high", "text_verbosity": "high"}
	if w := OpenAICompatibleCommonOptionWarnings(opts); len(w) != 0 {
		t.Fatalf("warnings = %+v", w)
	}
	body := map[string]interface{}{}
	ApplyOpenAICompatibleCommonRequestOptions(body, opts)
	if len(body) != 0 {
		t.Fatalf("body = %+v, want no reasoning_effort / verbosity", body)
	}
	if _, ok := OpenAICompatibleReasoningEffortOption(opts); ok {
		t.Fatal("reasoning-effort read as reasoningEffort")
	}
}
