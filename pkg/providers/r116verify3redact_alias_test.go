package providers_test

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// A shared-value ladder under EVERY providerOptions key a provider reads (the
// directory name and each alias of r116vKeys, an alias the conformance cells
// do not use), at the first and the second level, never hangs or panics a call
// of any model kind. Default: the providers whose readers round 116 changed;
// R116V3_SWEEP=1 runs all providers (both need R116V3_ALIAS=1).
func TestR116v3LadderUnderEveryAliasKeyIsBounded(t *testing.T) {
	if os.Getenv("R116V3_ALIAS") == "" {
		t.Skip("set R116V3_ALIAS=1: each call spends about 1 to 5 s in the 2^22-unit budget walk, and the conformance watchdog is 8 s: on a loaded machine the cells report a false hang")
	}
	dirs := make([]string, 0, len(confProviderCtors))
	for d := range confProviderCtors {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	only := map[string]bool{}
	if os.Getenv("R116V3_SWEEP") == "" {
		for _, d := range []string{"fishaudio", "cartesia", "revai", "xai", "openai", "prodia", "openresponses"} {
			only[d] = true
		}
	}
	var bad []string
	cellsRun := 0
	for _, dir := range dirs {
		if len(only) > 0 && !only[dir] {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		keys := append([]string{dir}, r116vKeys[dir]...)
		seen := map[string]bool{}
		for _, cell := range cells {
			if cell.Variant.axis != "C-options" || cell.Variant.name != "absent" {
				continue
			}
			id := cell.Kind + "/" + cell.Method
			if seen[id] {
				continue
			}
			seen[id] = true
			for _, key := range keys {
				for shape, v := range map[string]interface{}{
					"slice 1st": map[string]interface{}{"x": adversarial.LadderSlice(40), "user": "u"},
					"map 2nd":   map[string]interface{}{"x": map[string]interface{}{"y": adversarial.LadderMap(40)}},
					"ptr value": adversarial.LadderPtr(40),
				} {
					cellsRun++
					o := confExecute(dir, cell, confCall{kind: cell.Kind, method: cell.Method, po: map[string]interface{}{key: v}})
					if o.hang != "" || o.pnc != "" {
						bad = append(bad, fmt.Sprintf("%s %s key %q %s: hang=%q panic=%q", dir, id, key, shape, o.hang, o.pnc))
					}
				}
			}
		}
	}
	t.Logf("%d calls", cellsRun)
	if len(bad) > 0 {
		t.Errorf("%d unbounded or panicking calls:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
