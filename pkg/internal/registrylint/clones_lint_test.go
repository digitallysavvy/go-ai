package registrylint

import (
	"fmt"
	"regexp"
	"testing"
)

// rlCloneName is the rule for "this function copies a value the caller owns".
// A name belongs when it contains "clone" or "deepcopy" in any case, or starts
// with "copy" followed by a word that names a container or JSON value. A new
// copier with a name outside this rule is not seen; name copiers Clone*, or add
// the word here.
var rlCloneName = regexp.MustCompile(`(?i)clone|deep_?copy|^copy(Map|Slice|Object|Record|Header|Headers|Raw|Value|JSON|Any|Members|Fields|Options|Struct|Tool)`)

// TestRegistryClones fails when a clone / deep-copy function (top-level
// function or method under pkg/, matching rlCloneName) has no row in
// clones.tsv. W4 TestCloneNoAliasing mutates the source after cloning and
// checks that the copy shares no map, slice or pointer; it reads this table.
func TestRegistryClones(t *testing.T) {
	mod := rlRepo(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, fn := range mod.funcs {
		if !rlCloneName.MatchString(fn.name) {
			continue
		}
		found[fn.key] = "-"
		where[fn.key] = fmt.Sprintf("%s:%d", fn.file, fn.line)
	}
	if len(found) == 0 {
		t.Fatal("registrylint/clones: the scan found no clone function; the scanner or rlCloneName is broken")
	}
	rlCheck(t, mod, rlRegistry{
		name: "clones", tsv: "clones.tsv", item: "W4",
		what:  "a function or method whose name matches the clone / deep-copy rule (rlCloneName in clones_lint_test.go)",
		found: found, where: where,
	})
}
