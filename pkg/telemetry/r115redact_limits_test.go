package telemetry

import (
	"bytes"
	"strings"
	"testing"
)

func r115redactLeaky() string {
	return `"tools":[{"type":"mcp","authorization":"` + r115redactMarker + `"}]`
}

// Defined behaviour at the limits of the decoder: deeply nested, nested past
// the decoder's limit, huge, invalid UTF-8.
func TestR115redactLimits(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }

	// Deep but decodable: the credential at the root is still redacted and
	// the deep value kept.
	body := `{` + r115redactLeaky() + `,"extra":` + deep(9000) + `}`
	out, changed := redactBody(body)
	got := out.(string)
	if !changed || strings.Contains(got, r115redactMarker) || !strings.Contains(got, deep(9000)) {
		t.Errorf("deep body: changed=%v marker=%v deepKept=%v", changed, strings.Contains(got, r115redactMarker), strings.Contains(got, deep(9000)))
	}

	// Nested past the decoder's limit: cannot be read, replaced whole.
	body = `{` + r115redactLeaky() + `,"extra":` + deep(10050) + `}`
	out, changed = redactBody(body)
	if !changed || out.(string) != `"[redacted]"` {
		t.Errorf("too deep body: changed=%v out=%.80q", changed, out)
	}
	// A deep array of bodies and deep SSE payload likewise.
	for name, text := range map[string]string{
		"array":   deep(10050),
		"sse":     "data: " + body + "\n\n",
		"in text": `"` + strings.ReplaceAll(body, `"`, `\"`) + `"`,
	} {
		out, _ := redactBody(text)
		if strings.Contains(r115redactText(out), r115redactMarker) {
			t.Errorf("%s: marker kept", name)
		}
	}

	// Invalid UTF-8: unchanged bodies come back byte-identical; a changed
	// body is re-encoded with U+FFFD for the bad bytes; the credential goes.
	clean := []byte("{\"model\":\"m\xff\",\"n\":1}")
	if out, changed := redactBody(clean); changed || !bytes.Equal(out.([]byte), clean) {
		t.Errorf("clean invalid utf-8 body changed=%v", changed)
	}
	leaky := []byte("{\"model\":\"m\xff\"," + r115redactLeaky() + "}")
	out, changed = redactBody(leaky)
	if !changed || bytes.Contains(out.([]byte), []byte(r115redactMarker)) || !bytes.Contains(out.([]byte), []byte("m�")) {
		t.Errorf("leaky invalid utf-8 body: changed=%v out=%q", changed, out)
	}

	// Huge: a 12 MB body with the credential at the end.
	filler := strings.Repeat("x", 12<<20)
	big := `{"input":"` + filler + `",` + r115redactLeaky() + `}`
	out, changed = redactBody(big)
	if !changed || strings.Contains(out.(string), r115redactMarker) || !strings.Contains(out.(string), filler) {
		t.Errorf("huge body: changed=%v", changed)
	}
}

// Linear cost: the allocations of a redaction grow in proportion to the size
// of the text, for each text kind (no quadratic step), measured as counts.
func TestR115redactLinearAllocations(t *testing.T) {
	items := func(n int) string { return strings.TrimSuffix(strings.Repeat(`{"a":"b","c":[1,2,3]},`, n), ",") }
	kinds := map[string]func(n int) string{
		"object": func(n int) string { return `{"x":[` + items(n) + `],` + r115redactLeaky() + `}` },
		"array":  func(n int) string { return `[{` + r115redactLeaky() + `},` + items(n) + `]` },
		"jsonl": func(n int) string {
			return strings.Repeat(`{"a":1}`+"\n", n) + `{` + r115redactLeaky() + "}\n"
		},
		"sse": func(n int) string {
			return strings.Repeat("data: {\"a\":1}\n\n", n) + "data: {" + r115redactLeaky() + "}\n\n"
		},
		"sse multi-line": func(n int) string {
			return "data: {\n" + strings.Repeat("data: \"k\": 1,\n", n) + "data: " + r115redactLeaky() + "\n" + "data: }\n\n"
		},
		"duplicate keys": func(n int) string { return `{"x":[` + items(n) + `],"x":[],` + r115redactLeaky() + `}` },
		"double encoded": func(n int) string {
			return r115redactJSON(`{"x":[` + items(n) + `],` + r115redactLeaky() + `}`)
		},
		"unreadable": func(n int) string { return `{"x":[` + items(n) + `],` + r115redactLeaky() + `, "y": [` },
		"no credential, ordinary": func(n int) string {
			return `{"x":[` + items(n) + `]}`
		},
	}
	for name, mk := range kinds {
		small, large := mk(2000), mk(8000)
		run := func(s string) float64 {
			return testing.AllocsPerRun(3, func() { _, _ = redactBody(s) })
		}
		a, b := run(small), run(large)
		if ratio := b / a; ratio > 5 || (ratio < 2.5 && name != "unreadable" && name != "no credential, ordinary") {
			t.Errorf("%s: allocations 2000 -> 8000 items: %.0f -> %.0f (ratio %.2f, want about 4)", name, a, b, ratio)
		}
	}
}

// A repeated key outside the credential positions is not a credential risk:
// the text is returned as it is. Inside them it is re-encoded from the
// decoded view (the last value).
func TestR115redactDuplicateKeyScope(t *testing.T) {
	plain := `{"model":"a","model":"b","messages":[{"role":"x","role":"y"}]}`
	if out, changed := redactBody(plain); changed || out.(string) != plain {
		t.Errorf("non-credential duplicates changed: %v %q", changed, out)
	}
	for name, text := range map[string]string{
		"root tools":       `{"tools":[{"type":"mcp","authorization":"` + r115redactMarker + `"}],"tools":[]}`,
		"inside a tool":    `{"tools":[{"type":"mcp","authorization":"` + r115redactMarker + `","authorization":null}]}`,
		"in provider opts": `{"providerOptions":{"gateway":{"byok":{"a":"` + r115redactMarker + `"},"byok":{}}}}`,
	} {
		out, changed := redactBody(text)
		if !changed || strings.Contains(out.(string), r115redactMarker) {
			t.Errorf("%s: changed=%v out=%q", name, changed, out)
		}
	}
}
