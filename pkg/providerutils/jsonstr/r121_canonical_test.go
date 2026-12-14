package jsonstr

import "testing"

// The same bytes on every Go release for a string with invalid UTF-8, a valid
// U+FFFD, and a backslash before the letters of the escape.
func TestR121CanonicalSpellingOfTheReplacementCharacter(t *testing.T) {
	for _, c := range []struct {
		name string
		v    any
		want string
	}{
		{"invalid byte", map[string]any{"k": "a\xffb"}, "{\"k\":\"a\uFFFDb\"}"},
		{"valid replacement character", []any{"a\uFFFDb"}, "[\"a\uFFFDb\"]"},
		{"two invalid bytes", "\xff\xfe", "\"\uFFFD\uFFFD\""},
		{"backslash then the letters", "x\\ufffdy", "\"x\\\\ufffdy\""},
		{"escaped backslash before an invalid byte", "\\\xff", "\"\\\\\uFFFD\""},
		{"plain", map[string]any{"a": "<&>"}, `{"a":"<&>"}`},
	} {
		got, err := MarshalCanonical(c.v)
		if err != nil || string(got) != c.want {
			t.Errorf("MarshalCanonical %s: %q (%v), want %q", c.name, got, err, c.want)
		}
	}
	got, err := StdMarshalCanonical(map[string]any{"k": "<\xff>"})
	if want := "{\"k\":\"\\u003c\uFFFD\\u003e\"}"; err != nil || string(got) != want {
		t.Errorf("StdMarshalCanonical: %q (%v), want %q", got, err, want)
	}
}
