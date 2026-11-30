package registrylint

import (
	"fmt"
	"strings"
	"testing"
)

// TestRegistryMarshalers fails when a type in a public package (any directory
// under pkg/ that is not below an internal/ directory) has MarshalJSON or
// UnmarshalJSON and no row in marshalers.tsv. W11c (Unmarshal(Marshal(x)) == x
// over every registered type, unknown members kept) reads this table.
//
// sig letters: M = MarshalJSON, U = UnmarshalJSON; a lower-case letter means the
// method is only promoted from an embedded module type (the type serializes
// itself through its embedded field, a classic source of dropped members).
// Methods promoted from types outside this module (time.Time, json.RawMessage)
// are not seen; a row is needed for those only when the type declares the
// method itself.
func TestRegistryMarshalers(t *testing.T) {
	mod := rlRepo(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, key := range rlSortedKeys(mod.types) {
		ty := mod.types[key]
		if ty.kind == "interface" || rlInInternal(ty.dir) {
			continue
		}
		all, promoted := mod.methodSet(ty)
		sig := ""
		for _, m := range []struct{ name, letter string }{{"MarshalJSON", "M"}, {"UnmarshalJSON", "U"}} {
			switch {
			case promoted[m.name]:
				sig += strings.ToLower(m.letter)
			case all[m.name]:
				sig += m.letter
			}
		}
		if sig == "" {
			continue
		}
		found[key] = sig
		where[key] = fmt.Sprintf("%s:%d", ty.file, ty.line)
	}
	if len(found) == 0 {
		t.Fatal("registrylint/marshalers: the scan found no MarshalJSON / UnmarshalJSON type; the scanner is broken")
	}
	rlCheck(t, mod, rlRegistry{
		name: "marshalers", tsv: "marshalers.tsv", item: "W11c",
		what:  "a type in a public package with MarshalJSON or UnmarshalJSON (own or promoted)",
		found: found, where: where,
	})
}

func rlInInternal(dir string) bool {
	return dir == "internal" || strings.Contains(dir, "/internal/") || strings.HasSuffix(dir, "/internal")
}
