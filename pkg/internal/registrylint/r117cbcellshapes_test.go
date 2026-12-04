package registrylint

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

// Round 117: the callback-cell lint (cbcell.Lint) sees func fields typed with a
// local func type or a Callback / Func / Hook / Handler name. cbcell.LintExtended
// also sees callbacks of another package's named func type, slices / maps /
// pointers of funcs, derived func types, anonymous nested structs and embedded
// funcs. This registry lists every field only the extended rule sees, with a
// verdict; a new one fails until it has a row.
var r117cbRe = regexp.MustCompile(`struct (\w+) has a func-typed exported field \((.*?)\)`)

func TestR117CallbackShapesRegistry(t *testing.T) {
	mod := rlRepo(t)
	narrow := map[string]bool{}
	found := map[string]string{}
	where := map[string]string{}
	root := mod.root
	var dirs []string
	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if n := d.Name(); n == "testdata" || strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, d := range dirs {
		rel, _ := filepath.Rel(root, d)
		rel = filepath.ToSlash(rel)
		// the narrow rule is cbcell.Lint's: what it flags with an empty table
		var nmsgs []string
		nmsgs = cbcell.LintCollect(t, d)
		for _, m := range nmsgs {
			if g := r117cbRe.FindStringSubmatch(m); g != nil {
				narrow[rel+"."+g[1]+"."+g[2]] = true
			}
		}
		for _, m := range cbcell.LintExtended(t, d, cbcell.Table{}, nil) {
			if g := r117cbRe.FindStringSubmatch(m); g != nil {
				k := rel + "." + g[1] + "." + g[2]
				if !narrow[k] {
					found[k] = "extended"
					where[k] = rel
				}
			}
		}
	}
	rlRequireAtLeast(t, "r117cbcell", "extended-only callback field", len(found), 3)
	rlCheck(t, mod, rlRegistry{name: "r117cbcell", tsv: "r117cbcellshapes.tsv", item: "W16",
		what: "an exported struct field holding a callback that only the extended cbcell rule sees", found: found, where: where})
}
