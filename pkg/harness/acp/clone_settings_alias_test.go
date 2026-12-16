package acp

import "testing"

// The copy of caller settings keeps the windows of one backing array as ONE
// copied backing array, so a write through one copied window shows through the
// others, as it does for the caller's windows. The windows are reached in the
// order 1, 3, 2, 2: the longest is not the first and not the last, and two
// windows have the same length, so a copy that sized the backing by the first
// window, by the last window, or that grew it on an equal length would give an
// earlier window a backing of its own.
func TestCloneSettingsWindowsOfOneArrayAliasInTheCopy(t *testing.T) {
	a := []any{0, 1, 2, 3}
	s := Settings{MCPServers: map[string]any{"k": []any{a[:1], a[:3], a[:2], a[:2]}}}
	if err := cloneCallerSettings(&s); err != nil {
		t.Fatal(err)
	}
	ws := s.MCPServers["k"].([]any)
	wantLen := []int{1, 3, 2, 2}
	for i, w := range ws {
		if got := len(w.([]any)); got != wantLen[i] {
			t.Fatalf("window %d: len %d, want %d", i, got, wantLen[i])
		}
	}
	for writer := range ws {
		ws[writer].([]any)[0] = writer
		for reader, w := range ws {
			if got := w.([]any)[0]; got != writer {
				t.Errorf("write through window %d: window %d reads %v, want %d (the copied windows must share one backing array)", writer, reader, got, writer)
			}
		}
	}
	if a[0] != 0 {
		t.Errorf("the copy wrote into the caller's array: %v", a)
	}
}
