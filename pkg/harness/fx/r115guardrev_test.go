package fx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func r115guardrevFile(content string) func(work string, fake map[string]string) {
	return func(work string, fake map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "a"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "a", "f.txt"), []byte(content), 0o640)
		fake[filepath.Join(work, "a", "f.txt")] = content
	}
}

// An ordinary edit whose result is over the guarded write's limit is not an
// error (it worked before the guarded write): the call asks for approval, and
// the approved write is the ordinary in-place one.
func TestR115guardrevEditPastTheLimitAsksForApproval(t *testing.T) {
	old := strings.Repeat("0123456789abcdef", 5000) + "TARGET" // 80006 bytes
	want := strings.Replace(old, "TARGET", "REPLACED", 1)
	work, approvals, toolErr := r115guardTurn(t, r115guardrevFile(old), "edit", map[string]any{"file_path": "a/f.txt", "old_string": "TARGET", "new_string": "REPLACED"}, true)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v; an edit over the limit must ask, not fail", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a", "f.txt")); string(b) != want {
		t.Fatalf("approved edit: %d bytes, want %d", len(b), len(want))
	}
}

// A large file edited down below the limit, and a small edit in a large file
// that stays under it, stay auto-approved (no spurious approvals).
func TestR115guardrevEditThatFitsStaysAutoApproved(t *testing.T) {
	filler := strings.Repeat("0123456789abcdef", 4000) // 64000 bytes
	for name, tc := range map[string]struct{ old, oldStr, newStr string }{
		"large file shrinks below the limit": {filler + strings.Repeat("Z", 10000), strings.Repeat("Z", 10000), "z"},
		"large file, small edit under it":    {filler + "TARGET", "TARGET", "REPLACED"},
	} {
		t.Run(name, func(t *testing.T) {
			work, approvals, toolErr := r115guardTurn(t, r115guardrevFile(tc.old), "edit", map[string]any{"file_path": "a/f.txt", "old_string": tc.oldStr, "new_string": tc.newStr}, false)
			if approvals != 0 || toolErr != nil {
				t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
			}
			want := strings.Replace(tc.old, tc.oldStr, tc.newStr, 1)
			if b, _ := os.ReadFile(filepath.Join(work, "a", "f.txt")); string(b) != want {
				t.Fatalf("%d bytes written, want %d", len(b), len(want))
			}
		})
	}
}

// Every target class the guarded write cannot replace faithfully asks for
// approval (one request) and the approved write is the ordinary in-place one:
// a symlink at the final name keeps being a symlink and its target changes;
// a read-only file asks and then fails like before the guarded write (the
// file is unchanged); a directory at the name fails after approval.
func TestR115guardrevNonReplaceableTargetsAskThenWriteInPlace(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	mk := func(work string, _ map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "a", "isdir"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "a", "real.txt"), []byte("old"), 0o644)
		_ = os.Symlink("real.txt", filepath.Join(work, "a", "link.txt"))
		_ = os.WriteFile(filepath.Join(work, "a", "ro.txt"), []byte("old"), 0o444)
	}
	for _, tc := range []struct {
		path    string
		wantErr bool
		check   func(t *testing.T, work string)
	}{
		{"a/link.txt", false, func(t *testing.T, work string) {
			if fi, err := os.Lstat(filepath.Join(work, "a", "link.txt")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("the symlink was replaced: %v %v", fi, err)
			}
			if b, _ := os.ReadFile(filepath.Join(work, "a", "real.txt")); string(b) != "new" {
				t.Errorf("target content %q", b)
			}
		}},
		{"a/ro.txt", true, func(t *testing.T, work string) {
			if b, _ := os.ReadFile(filepath.Join(work, "a", "ro.txt")); string(b) != "old" {
				t.Errorf("read-only file content %q", b)
			}
		}},
		{"a/isdir", true, func(*testing.T, string) {}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			work, approvals, toolErr := r115guardTurn(t, mk, "write", map[string]any{"file_path": tc.path, "content": "new"}, true)
			if approvals != 1 {
				t.Fatalf("approvals = %d, want 1", approvals)
			}
			if (toolErr != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", toolErr, tc.wantErr)
			}
			tc.check(t, work)
		})
	}
}
