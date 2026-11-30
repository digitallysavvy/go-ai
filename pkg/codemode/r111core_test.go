package codemode

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func r111coreNest(n int, inner string) string {
	s := inner
	for i := 0; i < n; i++ {
		s = "`a${" + s + "}b`"
	}
	return s
}

func TestR111coreFixtureCorpusUnchanged(t *testing.T) {
	f, err := os.Open("testdata/strip_node_cases.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Src string }
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		o, n := r110coreOldAssertNoDynamicImport(c.Src), assertNoDynamicImport(c.Src)
		if (o == nil) != (n == nil) || (o != nil && o.Error() != n.Error()) {
			t.Fatalf("case %d: old %v new %v", i, o, n)
		}
	}
	t.Logf("%d cases", len(cases))
}

func TestR111coreNestingBoundary(t *testing.T) {
	for _, inner := range []string{"1", "import('x')", "x.import('y')"} {
		for _, n := range []int{1, 12, 31, 32} {
			src := "return " + r111coreNest(n, inner)
			err := assertNoDynamicImport(src)
			if want := inner == "import('x')"; (err != nil) != want {
				t.Errorf("%d levels, %q: %v", n, inner, err)
			}
		}
		// 33 levels fails closed whatever is inside: never "no dynamic import".
		err := assertNoDynamicImport("return " + r111coreNest(33, inner))
		var us *UnsupportedSyntaxError
		if !errors.As(err, &us) || !strings.Contains(err.Error(), "nested more than 32 levels deep") {
			t.Errorf("33 levels, %q: %v", inner, err)
		}
	}
}
