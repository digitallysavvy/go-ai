//go:build !windows

package harnessutil

import (
	"os"
	"strings"
	"testing"
)

// CI ci/r117 (Linux, GNU set, plan fx/existing/write): an adversary chmod 000
// on the workspace or an ancestor of the target, after which the guarded write
// honestly succeeded through its cwd, was reported as "O2 success reported but
// the target is <nil> (lstat .../ws/a/b/cfg: permission denied)": the oracle
// read the target by its absolute path through the unsearchable directory.
// The oracle gives the path chain search permission back before it judges;
// it still judges the content, so a dishonest success stays a violation.
func TestR117integGuardOracleReadsThroughUnsearchableAncestors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches a mode-000 directory: the case cannot arise")
	}
	for _, role := range []string{"ws", "anc1", "parent"} {
		for _, content := range []string{gmNew, gmOld} {
			t.Run(role+"/"+strings.TrimSpace(content), func(t *testing.T) {
				lay := gmBuild(t.TempDir(), gmProfiles(t)[0], gmScenExisting)
				t.Cleanup(func() { gmForceRemove(lay.root) })
				if err := os.WriteFile(lay.target, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				dir := map[string]string{"ws": lay.ws, "parent": lay.parent}[role]
				if role == "anc1" {
					if len(lay.ancestors) == 0 {
						t.Skip("no ancestor between ws and parent")
					}
					dir = lay.ancestors[0]
				}
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(lay.target); err == nil {
					t.Fatal("precondition: the target is still reachable through a mode-000 directory")
				}
				r := &gmRun{t: t, lay: lay, api: "write", exit: 0, stdout: guardedWriteDoneOutput}
				r.oracleWrite(nil)
				var o2 []string
				for _, v := range r.viol {
					if strings.HasPrefix(v, "O2") {
						o2 = append(o2, v)
					}
				}
				honest := content == gmNew
				if honest && len(o2) > 0 {
					t.Fatalf("honest success judged a violation: %v", o2)
				}
				if !honest && len(o2) == 0 {
					t.Fatal("a success with the old content was not judged a violation")
				}
			})
		}
	}
}
