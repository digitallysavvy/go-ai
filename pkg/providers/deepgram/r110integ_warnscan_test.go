package deepgram

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/warnscan"
)

// TestR110integEveryWarningSanitizesCallerText replaces the two partial scans
// of round 110 (s1: only `Sprintf("... was ignored ...")`; s2: only the two
// stream files). It type-checks every non-test file of the package and fails
// on any types.Warning field (Type, Feature, Details, Message, Setting; a
// composite literal or a field assignment) whose text interpolates a value
// that is not constant, not a number, and not passed through
// sanitizeWarningText (TS 9f9e0fe290). transcription_model.go and
// speech_stream.go were covered by neither scan before.
func TestR110integEveryWarningSanitizesCallerText(t *testing.T) {
	res, err := warnscan.ScanDir(".", warnscan.Config{
		Sanitizer: "sanitizeWarningText",
		SafeFuncs: map[string]string{
			"joinRates": "joins the JS number text of a fixed list of sample / bit rates",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Findings {
		t.Error(f)
	}
	// The scan must see every file that builds a warning.
	scanned := map[string]bool{}
	for _, f := range res.Files {
		scanned[f] = true
	}
	names, _ := filepath.Glob("*.go")
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "types.Warning{") && !scanned[name] {
			t.Errorf("%s builds a warning but was not scanned", name)
		}
	}
	// 63 warning fields at round 110; a scan that lost its sites passes
	// silently otherwise.
	if res.Sites < 60 {
		t.Errorf("scanned only %d warning fields; the scan lost its sites", res.Sites)
	}
}
