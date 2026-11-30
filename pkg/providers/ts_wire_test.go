package providers_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// TestTSWire replays every recorded TS provider test (testdata/tswire, see
// pkg/internal/tsfixture/record/README.md) through the Go provider of the
// same name: the HTTP requests the Go model sends are diffed against the
// requests the TS model sent, and the returned values against the TS result.
//
// TSWIRE_PKG=<ts package> narrows the run; TSWIRE_REPORT=1 prints all
// differences instead of failing on them (used when triaging).
func TestTSWire(t *testing.T) {
	files, _ := filepath.Glob("testdata/tswire/*.jsonl.gz")
	if len(files) == 0 {
		t.Skip("no recordings")
	}
	// TSWIRE_PKG is a comma-separated list of TS packages to replay; empty
	// means all of them. CI splits the run into groups with it.
	only := map[string]bool{}
	for _, name := range strings.Split(os.Getenv("TSWIRE_PKG"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			only[name] = true
		}
	}
	for _, f := range files {
		pkg, _, _ := strings.Cut(strings.TrimSuffix(filepath.Base(f), ".jsonl.gz"), "__")
		if len(only) > 0 && !only[pkg] {
			continue
		}
		suite, ok := wireSuites[pkg]
		if !ok {
			continue
		}
		f, suite := f, suite
		t.Run(pkg, func(t *testing.T) { tsfixture.RunWire(t, f, suite) })
	}
}
