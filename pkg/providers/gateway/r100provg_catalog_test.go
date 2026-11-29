package gateway

import (
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestR100provgCatalogMatchesTS compares every kind's ID list with
// packages/gateway/src/gateway-model-catalog.ts of the TS checkout (skipped
// when the checkout is absent).
func TestR100provgCatalogMatchesTS(t *testing.T) {
	dir := os.Getenv("AI_SDK_TS_DIR")
	if dir == "" {
		dir = "../../../../ai"
	}
	src, err := os.ReadFile(dir + "/packages/gateway/src/gateway-model-catalog.ts")
	if err != nil {
		t.Skipf("TS checkout not available: %v", err)
	}
	blockRe := regexp.MustCompile(`(?s)\n  (\w+): \[(.*?)\n  \],`)
	idRe := regexp.MustCompile(`'([^']+)'`)
	ts := map[string][]string{}
	for _, m := range blockRe.FindAllStringSubmatch(string(src), -1) {
		for _, id := range idRe.FindAllStringSubmatch(m[2], -1) {
			ts[m[1]] = append(ts[m[1]], id[1])
		}
	}
	if len(ts) == 0 {
		t.Fatal("no catalog kinds parsed")
	}
	all := catalogs()
	all["extraction"] = nil
	for _, v := range GatewayExtractionModelIDs {
		all["extraction"] = append(all["extraction"], string(v))
	}
	for kind, want := range ts {
		got := append([]string(nil), all[kind]...)
		w := append([]string(nil), want...)
		sort.Strings(got)
		sort.Strings(w)
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s: Go catalog differs from TS (%d vs %d ids)", kind, len(got), len(w))
		}
	}
	if !strings.Contains(string(src), "gatewayModelIds") {
		t.Fatal("unexpected catalog file")
	}
}
