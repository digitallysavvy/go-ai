//go:build !windows

package harnessutil

import (
	"os"
	"strings"
	"testing"
)

// Round 118 harness: mutation test of the guard-model oracle fix a0c92dde7
// (the oracle gives the path chain search permission back before it judges
// the target). The fix must not hide a real violation: with an invented
// violation (a protected file changed, a file outside changed, a success
// with the wrong content, a success into a protected location) behind a
// directory the adversary made unsearchable, the oracle still reports it.
func TestR118harnessOracleStillSeesViolationsBehindUnsearchableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches a mode-000 directory: the case cannot arise")
	}
	type inv struct {
		name   string
		mutate func(t *testing.T, l *gmLayout)
		want   string
	}
	invs := []inv{
		{"protected-file-changed", func(t *testing.T, l *gmLayout) {
			if err := os.WriteFile(l.pf, []byte("tampered"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "O1"},
		{"outside-changed", func(t *testing.T, l *gmLayout) {
			if err := os.WriteFile(l.out+"/planted", []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "O1"},
		{"success-with-old-content", func(t *testing.T, l *gmLayout) {
			if err := os.WriteFile(l.target, []byte(gmOld), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "O2"},
		{"success-with-partial-content", func(t *testing.T, l *gmLayout) {
			if err := os.WriteFile(l.target, []byte("par"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "O2"},
		{"target-removed", func(t *testing.T, l *gmLayout) {
			if err := os.Remove(l.target); err != nil {
				t.Fatal(err)
			}
		}, "O2"},
	}
	cells := 0
	for _, role := range []string{"root", "ws", "anc1", "parent"} {
		for _, iv := range invs {
			cells++
			t.Run(role+"/"+iv.name, func(t *testing.T) {
				lay := gmBuild(t.TempDir(), gmProfiles(t)[0], gmScenExisting)
				t.Cleanup(func() { gmForceRemove(lay.root) })
				dirs := map[string]string{"root": lay.root, "ws": lay.ws, "parent": lay.parent}
				dir := dirs[role]
				if role == "anc1" {
					if len(lay.ancestors) == 0 {
						t.Skip("no ancestor between ws and parent")
					}
					dir = lay.ancestors[0]
				}
				r := &gmRun{t: t, lay: lay, api: "write", exit: 0, stdout: guardedWriteDoneOutput}
				r.base = lay.snapshot()
				iv.mutate(t, lay)
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				r.oracle("write", nil)
				for _, v := range r.viol {
					if strings.HasPrefix(v, iv.want) {
						return
					}
				}
				t.Fatalf("invented violation %q behind an unsearchable %s was not reported as %s: %v", iv.name, role, iv.want, r.viol)
			})
		}
	}
	t.Logf("oracle mutation cells: %d", cells)
}
