package analyzers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSiteCheck runs every analyzer over the module (every build-tag
// variant) with the committed tables: a finding fails the test with the line
// sitecheck prints. SITECHECK_HOST=1 checks the host variant only (local
// iteration); CI runs the full set.
func TestSiteCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig{Dir: root}
	if os.Getenv("SITECHECK_HOST") == "1" {
		cfg.Variants, cfg.NoCensus = []Variant{}, true
	}
	prog, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := Run(prog, filepath.Join(root, "pkg", "internal", "analyzers", "tables"), All())
	for _, f := range res.Findings {
		t.Error(f.String())
	}
	for _, a := range All() {
		t.Logf("%s: %s", a.Name, strings.Join(res.Notes[a.Name], "; "))
	}
	t.Logf("variants %v", prog.Variants)
	// the class is still seen: a scan that stopped enumerating would pass
	if n := len(res.Passes["callerreach"].Reach.Sites()["go"]); n < 50 {
		t.Errorf("only %d go statements seen: the enumeration stopped seeing the class", n)
	}
}
