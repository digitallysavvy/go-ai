package cbcell

import (
	"os"
	"path/filepath"
	"testing"
)

// The narrow (round 116) and the extended rule differ exactly on the shapes
// the extended one adds, and Lint follows the LintIsExtended switch.
func TestR118infraNarrowAndExtendedShapes(t *testing.T) {
	dir := t.TempDir()
	src := "package s\n\ntype Direct struct{ OnX func() }\ntype Slice struct{ Hooks []func() }\ntype Map struct{ Hooks map[string]func() }\ntype Foreign struct{ OnX other.TokenFunc }\ntype Plain struct{ N int }\n"
	if err := os.WriteFile(filepath.Join(dir, "s.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	has := func(msgs []string, name string) bool {
		for _, m := range msgs {
			if len(m) > 0 && contains(m, "struct "+name+" ") {
				return true
			}
		}
		return false
	}
	narrow := lintShapes(t, dir, Table{}, nil, true)
	ext := lintShapes(t, dir, Table{}, nil, false)
	if !has(narrow, "Direct") || !has(narrow, "Foreign") {
		t.Errorf("narrow rule lost a round-116 shape: %v", narrow)
	}
	for _, n := range []string{"Slice", "Map"} {
		if has(narrow, n) {
			t.Errorf("narrow rule reports %s, which only the extended rule sees", n)
		}
		if !has(ext, n) {
			t.Errorf("extended rule misses %s: %v", n, ext)
		}
	}
	if has(ext, "Plain") || has(narrow, "Plain") {
		t.Error("a struct without a func field is reported")
	}
	if len(ext) <= len(narrow) {
		t.Errorf("the extended rule (%d) does not see more than the narrow one (%d)", len(ext), len(narrow))
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
