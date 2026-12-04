package ai

// Round 117 core2: every func-typed option callback of the r116 entries
// (about 250 leaves) that BLOCKS until the call's context is cancelled, and
// that RE-ENTERS the SDK with a complete nested call. Oracle: the process
// survives and the call ends (a callback waiting for the caller's signal must
// not hold the call, or a lock the nested call needs, for ever).

import (
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

func TestR117core2CallbackBlockAndReenter(t *testing.T) {
	if os.Getenv("R116_PANIC_CASE") != "" {
		t.Skip("child")
	}
	for _, kind := range []string{"block", "reenter"} {
		for _, entry := range r116pEntries() {
			leaves := r116pLeaves(entry)
			sort.Slice(leaves, func(i, j int) bool { return leaves[i].path < leaves[j].path })
			for _, l := range leaves {
				l, kind, entry := l, kind, entry
				t.Run(kind+"/"+entry+"/"+strings.TrimPrefix(l.path, entry+"Options."), func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR116SweepLifecycle2aPanicChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R116_PANIC_CASE="+entry+"|"+l.path, "R117_PANIC_KIND="+kind)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					i := strings.Index(out, "R116-RESULT ")
					if err != nil || i < 0 {
						if len(out) > 1200 {
							out = out[:1200]
						}
						t.Fatalf("the process ended (%v):\n%s", err, out)
					}
					line := strings.SplitN(out[i:], "\n", 2)[0]
					key := entry + "/" + strings.TrimPrefix(l.path, entry+"Options.")
					if _, listed := r116pNotReached[key]; listed || strings.Contains(line, "not-reached") {
						t.Skip("not reached")
					}
					if strings.Contains(line, "outcome=hang") {
						t.Fatalf("a callback that %ss hangs the call: %s", kind, line)
					}
				})
			}
		}
	}
}
