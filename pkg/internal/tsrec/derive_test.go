package tsrec

import "testing"

func TestParsePath(t *testing.T) {
	for _, src := range []string{"a.b", "a?.b[0].c", `a["k"].length`, "a[1]"} {
		if _, ok := parsePath(src); !ok {
			t.Errorf("%q should be a path", src)
		}
	}
	for _, src := range []string{"f(a)", "a.b()", "a + b", "result.map(x => x)", "", "a.", "a[b]", "!a.b"} {
		if _, ok := parsePath(src); ok {
			t.Errorf("%q must not be a path", src)
		}
	}
}

func TestDerivedPathNeedsExactReproduction(t *testing.T) {
	res := map[string]interface{}{"error": &ErrVal{Name: "E", Message: "m"}, "list": []interface{}{"x", "y"}}
	if _, ok := derivedPath("r.error.name", res, "E"); !ok {
		t.Error("path reproducing the received value must be accepted")
	}
	if _, ok := derivedPath("r.error.name", res, "other"); ok {
		t.Error("path that does not reproduce the received value must be rejected")
	}
	if _, ok := derivedPath("r.list[1]", res, "y"); !ok {
		t.Error("index path")
	}
	if _, ok := derivedPath("r.missing.x", res, "y"); ok {
		t.Error("a path JS would throw on must be rejected")
	}
	if _, ok := derivedPath("r.missing?.x", res, Undefined{}); !ok {
		t.Error("optional chain on a missing value is undefined")
	}
	if _, ok := derivedPath("r", res, res); ok {
		t.Error("a bare identifier is not a derived path")
	}
}
