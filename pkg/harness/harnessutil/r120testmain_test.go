package harnessutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
)

// The guard-model tests (TestR116guardmodel*, TestR116verifyguard*) run bash
// scripts that can block on a FIFO. While the test binary lives, a deadline
// kills the script's process group; when the binary itself is killed (a
// timeout panic, SIGQUIT) nothing does, and the scripts stay behind with their
// temp dirs. TestMain makes that leak visible and self-limiting: at the start
// it removes the temp dirs of earlier runs of these tests that are older than
// a day and reports (never kills) the processes of earlier runs that are still
// alive, found by the temp dir prefix in their command line.

const r120staleAfter = 24 * time.Hour

var r120prefixes = []string{"TestR116guardmodel", "TestR116verifyguard"}

func TestMain(m *testing.M) {
	r120reportEarlierRuns(os.Stderr)
	// Round 133: the package fails when this binary leaves a child process of
	// its own behind (a guard script, a helper it forked).
	procleak.Main(m)
}

func r120reportEarlierRuns(w *os.File) {
	tmp := filepath.Clean(os.TempDir())
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	removed := 0
	var patterns []string
	for _, e := range entries {
		for _, p := range r120prefixes {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), p) {
				continue
			}
			info, err := e.Info()
			if err == nil && time.Since(info.ModTime()) > r120staleAfter {
				if os.RemoveAll(filepath.Join(tmp, e.Name())) == nil {
					removed++
				}
			}
		}
	}
	for _, p := range r120prefixes {
		patterns = append(patterns, regexp.QuoteMeta(filepath.Join(tmp, p)))
	}
	// pgrep -f matches the command line (the scripts carry their temp paths).
	out, _ := exec.Command("pgrep", "-f", strings.Join(patterns, "|")).Output()
	var pids []string
	for _, f := range strings.Fields(string(out)) {
		if f != fmt.Sprint(os.Getpid()) {
			pids = append(pids, f)
		}
	}
	if removed > 0 {
		_, _ = fmt.Fprintf(w, "harnessutil TestMain: removed %d stale temp dir(s) of earlier guard-model runs under %s\n", removed, tmp)
	}
	if len(pids) > 0 {
		_, _ = fmt.Fprintf(w, "harnessutil TestMain: %d process(es) of earlier guard-model runs are still alive (scripts blocked on a FIFO after their test binary was killed); NOT killed: pids %s\n", len(pids), strings.Join(pids, " "))
	}
}
