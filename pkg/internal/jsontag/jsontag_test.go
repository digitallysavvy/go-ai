package jsontag

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// probeTags are tag values the tests give a field of a struct built at run
// time (a literal tag would be reported by staticcheck as malformed).
var probeTags = []string{
	"a", "a b", "é", "a'b", `x"y`, "n\u2028", "<x>", "-,", ",", "o,p",
	"q!#$%&()*+-./:;<=>?@[]^_{|}~", `a\b`, "'quoted'", "9lives", "_u", "s`t", "m\tn",
	"a\xffb",
}

// Name predicts the member names the encoder of the running Go release writes:
// each field alone in a struct, the written name is Name(tag) or the Go field
// name when Name is empty (or no member when the encoder drops the field).
func TestNameMatchesTheRunningEncoder(t *testing.T) {
	for i, tag := range probeTags {
		sf := reflect.StructField{Name: "F" + strconv.Itoa(i), Type: reflect.TypeOf(0), Tag: reflect.StructTag(`json:"` + escape(tag) + `"`)}
		one := reflect.StructOf([]reflect.StructField{sf})
		b, err := json.Marshal(reflect.New(one).Elem().Interface())
		if err != nil {
			t.Fatalf("%s %q: %v", sf.Name, sf.Tag, err)
		}
		var m map[string]int
		if err := json.Unmarshal(b, &m); err != nil || len(m) != 1 {
			t.Fatalf("%s %q: encoder wrote %s (%v)", sf.Name, sf.Tag, b, err)
		}
		want := Name(sf.Tag.Get("json"))
		if want == "" {
			want = sf.Name
		}
		if _, ok := m[want]; !ok {
			t.Errorf("%s json:%q: Name says %q, the encoder wrote %s", sf.Name, sf.Tag.Get("json"), want, b)
		}
	}
}

// Both rules, pinned on every release.
func TestTheTwoRules(t *testing.T) {
	for _, c := range []struct{ tag, v1, v2 string }{
		{"", "", ""},
		{",omitempty", "", ""},
		{"a", "a", "a"},
		{"a,omitempty", "a", "a"},
		{"a b", "a b", "a b"},
		{"é", "é", "é"},
		{"a'b", "", "a"},
		{`a"b`, "", "a"},
		{`a\b`, "", "a"},
		{"n ", "", "n "},
		{"'q'", "", ""},
		{`"q"`, "", ""},
		{"-,", "-", "-"},
		{"<x>", "<x>", "<x>"},
		{"s`t", "", "s"},
		{"m\tn", "", "m\tn"},
		{"1a'", "", ""},
		// Invalid UTF-8: up to 1.26 the name is dropped (U+FFFD is not a
		// letter); on 1.27 each bad byte becomes U+FFFD.
		{"a\xffb", "", "a\uFFFDb"},
		{"a\xffb,omitempty", "", "a\uFFFDb"},
	} {
		if got := NameV1(c.tag); got != c.v1 {
			t.Errorf("NameV1(%q) = %q, want %q", c.tag, got, c.v1)
		}
		if got := NameV2(c.tag); got != c.v2 {
			t.Errorf("NameV2(%q) = %q, want %q", c.tag, got, c.v2)
		}
	}
}

// HasOption predicts what the running encoder does with the ,string option:
// each field alone in a struct, the value is written quoted when the tag lists
// the option.
func TestHasOptionMatchesTheRunningEncoder(t *testing.T) {
	for _, tag := range []string{
		"a,string", ",string", "a,omitempty,string", "a,string,omitempty", "a,string<", "a,xstring", "a,string_",
		"a,String", "a, string", "a,,string", "a,string,", "a,case:ignore,string", "a'b,string", "a\"b,string",
		`a\b,string`, "é,string", "a,'string'", "a;string", "a,string:x", "a,omitzero,string", "a,<,string",
	} {
		one := reflect.StructOf([]reflect.StructField{{Name: "X", Type: reflect.TypeOf(0), Tag: reflect.StructTag(`json:"` + escape(tag) + `"`)}})
		val := reflect.New(one).Elem()
		val.Field(0).SetInt(7)
		out, err := json.Marshal(val.Interface())
		if err != nil {
			t.Logf("tag %q: encoder error %v (skipped)", tag, err)
			continue
		}
		quotedZero := strings.Contains(string(out), `:"7"`)
		if got := HasOption(tag, "string"); got != quotedZero {
			t.Errorf("HasOption(%q, string) = %v, the encoder wrote %s", tag, got, out)
		}
	}
}

func escape(tag string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(tag)
}
