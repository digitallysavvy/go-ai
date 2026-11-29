package anthropic

import "testing"

// The clear_thinking keep object is caller input: its keys match exactly, as
// zod strips a differently cased key (round 102 integrator; the rest of the
// edit decode was made exact-key by clsa).
func TestR102integClearThinkingKeepKeysAreExact(t *testing.T) {
	var cm ContextManagement
	if err := cm.UnmarshalJSON([]byte(`{"edits":[{"type":"clear_thinking_20251015","keep":{"TYPE":"thinking_turns","Value":3}}]}`)); err != nil {
		t.Fatal(err)
	}
	e, ok := cm.Edits[0].(*ClearThinkingEdit)
	if !ok {
		t.Fatalf("edit = %T", cm.Edits[0])
	}
	k, ok := e.Keep.(*KeepRecentThinkingTurns)
	if !ok || k.Type != "" || k.Value != 0 {
		t.Fatalf("keep = %#v, want the mis-cased keys ignored", e.Keep)
	}
	var ok2 ContextManagement
	if err := ok2.UnmarshalJSON([]byte(`{"edits":[{"type":"clear_thinking_20251015","keep":{"type":"thinking_turns","value":3}}]}`)); err != nil {
		t.Fatal(err)
	}
	if k := ok2.Edits[0].(*ClearThinkingEdit).Keep.(*KeepRecentThinkingTurns); k.Type != "thinking_turns" || k.Value != 3 {
		t.Fatalf("keep = %#v", k)
	}
}
