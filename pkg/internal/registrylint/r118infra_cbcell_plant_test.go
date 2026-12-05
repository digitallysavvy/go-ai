package registrylint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

// Round 118: a lint must be able to FAIL. One invented violation per shape is
// planted in a synthetic package; cbcell.LintExtended must report each, must
// not report the clean struct, and must honour a table row / an exemption.
func TestR118infraCbcellLintExtendedFailsOnPlantedShapes(t *testing.T) {
	src := `package synth

import "other"

type localFn func(int)
type derived localFn

type Plain struct{ Name string }
type Embedded struct{ localFn }

type DirectFn struct{ OnX func() }
type LocalNamed struct{ OnX localFn }
type Derived struct{ OnX derived }
type Slice struct{ Hooks []func() }
type Map struct{ Hooks map[string]func() }
type Ptr struct{ OnX *func() }
type Array struct{ OnX [2]func() }
type Foreign struct{ OnX other.TokenFunc }
type ForeignPtrSlice struct{ OnX []*other.TokenFunc }
type Nested struct{ Inner struct{ Cb func() } }
type Exempt struct{ OnX func() }
type Tabled struct{ OnX func() }
type unexportedStruct struct{ OnX func() }
type HiddenField struct{ onX func() }
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "synth.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	table := cbcell.Table{"Tabled": cbcell.Entry{}}
	msgs := cbcell.LintExtended(t, dir, table, map[string]string{"Exempt": "covered elsewhere (synthetic)"})
	got := map[string]bool{}
	for _, m := range msgs {
		if g := r117cbRe.FindStringSubmatch(m); g != nil {
			got[g[1]] = true
		}
	}
	for _, s := range []string{"Embedded", "DirectFn", "LocalNamed", "Derived", "Slice", "Map", "Ptr", "Array", "Foreign", "ForeignPtrSlice", "Nested"} {
		if !got[s] {
			t.Errorf("LintExtended did not report the planted violation in struct %s (reported %v)", s, msgs)
		}
	}
	for _, s := range []string{"Plain", "Exempt", "Tabled", "unexportedStruct", "HiddenField"} {
		if got[s] {
			t.Errorf("LintExtended reported struct %s, which has no uncovered exported callback", s)
		}
	}
	// an exemption that claims "no func field" is enforced
	msgs = cbcell.LintExtended(t, dir, cbcell.Table{}, map[string]string{"DirectFn": "no func field here"})
	if !strings.Contains(strings.Join(msgs, "\n"), "exempt as") {
		t.Errorf("a false 'no func field' exemption is not reported: %v", msgs)
	}
}
