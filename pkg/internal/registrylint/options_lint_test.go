package registrylint

import (
	"fmt"
	"strings"
	"testing"
)

// TestRegistryOptions fails when an exported struct whose name ends in
// "Options" appears under pkg/providers without a row in options.tsv. W8
// (typed struct equals map form, typed nil and null absent, case-variant key
// rejected, every field tagged) reflects over exactly the rows of this table.
//
// Scope: exported struct types named *Options in any package below
// pkg/providers, including pkg/providers/gemini. Config structs, Settings
// structs and unexported types are not options structs in this sense.
func TestRegistryOptions(t *testing.T) {
	mod := rlRepo(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, key := range rlSortedKeys(mod.types) {
		ty := mod.types[key]
		if ty.kind != "struct" || !strings.HasPrefix(ty.dir, "pkg/providers/") {
			continue
		}
		if !strings.HasSuffix(ty.name, "Options") || ty.name[0] < 'A' || ty.name[0] > 'Z' {
			continue
		}
		found[key] = "-"
		where[key] = fmt.Sprintf("%s:%d", ty.file, ty.line)
	}
	if len(found) == 0 {
		t.Fatal("registrylint/options: the scan found no *Options struct under pkg/providers; the scanner is broken")
	}
	rlCheck(t, mod, rlRegistry{
		name: "options", tsv: "options.tsv", item: "W8",
		what:  "an exported struct type named *Options under pkg/providers",
		found: found, where: where,
	})
}
