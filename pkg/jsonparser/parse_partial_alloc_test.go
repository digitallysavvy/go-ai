package jsonparser

import (
	"runtime"
	"strings"
	"testing"
)

// parsePartialAllocBytes is the bytes ParsePartialJSON allocates on text,
// the least of a few runs (another goroutine's allocation only adds).
func parsePartialAllocBytes(text string) uint64 {
	var best uint64
	for i := 0; i < 5; i++ {
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		r := ParsePartialJSON(text)
		runtime.ReadMemStats(&m1)
		runtime.KeepAlive(r)
		if n := m1.TotalAlloc - m0.TotalAlloc; i == 0 || n < best {
			best = n
		}
	}
	return best
}

// TestParsePartialJSONCopiesAStreamedTextOnce: a streamed object parsed on
// every delta is parsed whole each time, so each copy of the text the parse
// makes is paid per delta. The repair keeps one copy (the input's bytes, then
// the repaired JSON in the same buffer) besides the decoded value; it used to
// copy the text for every closer it appended and once more to decode it.
func TestParsePartialJSONCopiesAStreamedTextOnce(t *testing.T) {
	body := strings.Repeat("abcdefghij", 20000) // 200 KB
	for _, c := range []struct{ name, text string }{
		{"string", `{"value":"` + body},
		{"nested", `{"a":{"b":[{"value":"` + body},
	} {
		t.Run(c.name, func(t *testing.T) {
			if r := ParsePartialJSON(c.text); r.State != ParseStateRepaired {
				t.Fatalf("state = %s, want %s", r.State, ParseStateRepaired)
			}
			got := parsePartialAllocBytes(c.text)
			// the input's copy, the decoded string, and the decoder's own
			// work: under three and a half copies of the text
			limit := uint64(len(c.text)) * 7 / 2
			t.Logf("%s: %.2f copies", c.name, float64(got)/float64(len(c.text)))
			if got > limit {
				t.Fatalf("ParsePartialJSON allocated %d bytes on a %d byte text (%.1f copies), want at most %d", got, len(c.text), float64(got)/float64(len(c.text)), limit)
			}
		})
	}
}

// TestFixJSONPartsJoinToFixJSON checks that the two parts ParsePartialJSON
// builds the repaired JSON from are FixJSON's result, with the prefix a
// prefix of the input.
func TestFixJSONPartsJoinToFixJSON(t *testing.T) {
	for _, in := range []string{
		``, `{`, `{"a`, `{"a":`, `{"a":"x`, `{"a":[1,{"b":tr`, `[{"a":"é`[:7], `{"a":1}`, `"abc`, `nul`, `[1,2`, `{"a":"\u00`,
	} {
		prefix, suffix := fixJSONParts(in)
		if !strings.HasPrefix(in, prefix) {
			t.Errorf("fixJSONParts(%q) prefix %q is not a prefix of the input", in, prefix)
		}
		if got, want := prefix+suffix, FixJSON(in); got != want {
			t.Errorf("fixJSONParts(%q) = %q + %q, FixJSON = %q", in, prefix, suffix, want)
		}
	}
}
