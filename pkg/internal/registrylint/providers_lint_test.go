package registrylint

import (
	"fmt"
	"strings"
	"testing"
)

// TestRegistryProviders fails when a directory directly below pkg/providers
// holds production Go files and has no row in providers.tsv. W5 (provider
// conformance matrix, sibling parity) takes its provider list from this table.
//
// sig is the sorted, comma-joined set of Do* model methods found on the
// package's types (own or promoted through embedded module types), for example
// "DoEmbed,DoGenerate,DoStream". A provider that gains or loses a model kind
// changes its sig, so the row is revisited when the capability changes. Use the
// note column (4th) for the sibling group, e.g. "group=gemini".
func TestRegistryProviders(t *testing.T) {
	mod := rlRepo(t)
	const root = "pkg/providers/"
	caps := map[string]map[string]bool{}
	for dir := range mod.dirs {
		rest, ok := strings.CutPrefix(dir, root)
		if ok && !strings.Contains(rest, "/") {
			caps[rest] = map[string]bool{}
		}
	}
	for _, key := range rlSortedKeys(mod.types) {
		ty := mod.types[key]
		rest, ok := strings.CutPrefix(ty.dir, root)
		if !ok || caps[rest] == nil || ty.kind == "interface" {
			continue
		}
		all, _ := mod.methodSet(ty)
		for n := range all {
			if strings.HasPrefix(n, "Do") && len(n) > 2 && n[2] >= 'A' && n[2] <= 'Z' {
				caps[rest][n] = true
			}
		}
	}
	found := map[string]string{}
	where := map[string]string{}
	for _, name := range rlSortedKeys(caps) {
		sig := strings.Join(rlSortedKeys(caps[name]), ",")
		if sig == "" {
			sig = "-"
		}
		found[root+name] = sig
		where[root+name] = fmt.Sprintf("%s%s/", root, name)
	}
	if len(found) < 10 {
		t.Fatalf("registrylint/providers: the scan found only %d provider directories; the scanner is broken", len(found))
	}
	rlCheck(t, mod, rlRegistry{
		name: "providers", tsv: "providers.tsv", item: "W5",
		what:  "a directory directly below pkg/providers with production Go files",
		found: found, where: where,
	})
}
