package assemblyai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/warnscan"
)

// TestR110integEveryWarningSanitizesCallerText: every types.Warning field
// built in a non-test file of the package (speech, batch transcription and
// the round-110 streaming transcription) is constant, a number, or passed
// through toWarningText (TS 0ebc3a9c35). s5 covered the two speech sites
// only; s4 added transcription warnings after it.
func TestR110integEveryWarningSanitizesCallerText(t *testing.T) {
	res, err := warnscan.ScanDir(".", warnscan.Config{Sanitizer: "toWarningText"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Findings {
		t.Error(f)
	}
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
	t.Logf("warning fields scanned: %d", res.Sites)
	if res.Sites < 25 {
		t.Errorf("scanned only %d warning fields; the scan lost its sites", res.Sites)
	}
}
