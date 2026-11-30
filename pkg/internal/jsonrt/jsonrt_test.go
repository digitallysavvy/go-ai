package jsonrt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryMarshalerRowHasARoundTripCase fails while any marshalers.tsv row is
// still "uncovered:W11c": a new type with MarshalJSON / UnmarshalJSON is first
// reported by TestRegistryMarshalers (it prints the row to add); this test then
// refuses the placeholder, so the type cannot be merged without a round-trip
// case (Run checks the case table against the rows that name it).
func TestEveryMarshalerRowHasARoundTripCase(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "pkg", "internal", "registrylint", "marshalers.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range strings.Split(string(b), "\n") {
		cols := strings.Split(ln, "\t")
		if strings.HasPrefix(ln, "#") || len(cols) < 3 || cols[2] != "uncovered:W11c" {
			continue
		}
		pkg := cols[0][:strings.LastIndex(cols[0], ".")]
		typ := cols[0][strings.LastIndex(cols[0], ".")+1:]
		t.Errorf("%s has no JSON round-trip case. In %s/roundtrip_test.go (create it from pkg/provider/types/roundtrip_test.go if missing) add\n\tjsonrt.Case{Key: %q, Type: reflect.TypeFor[%s]()}\nto the table passed to jsonrt.Run(t, %q, ...), run JSONRT_UPDATE=1 go test ./%s -run TestJSONRoundTripAllTypes, review testdata/roundtrip/golden.txt, and set the row's covered_by column to %s:TestJSONRoundTripAllTypes. A type that cannot round trip gets OneWay (with the reason) or Known (defect id in cr-th-L.md), never silence.", cols[0], pkg, cols[0], typ, pkg, pkg, pkg)
	}
}

func TestSameJSONIgnoresKeyOrderOnly(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{`{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":null}`, `{}`, false},
		{`{"a":[]}`, `{"a":null}`, false},
		{`{"a":1.0}`, `{"a":1}`, false}, // numbers compare as written
	} {
		if got := sameJSON([]byte(tc.a), []byte(tc.b)); got != tc.want {
			t.Errorf("sameJSON(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
