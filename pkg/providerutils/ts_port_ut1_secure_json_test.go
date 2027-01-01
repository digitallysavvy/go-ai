package providerutils_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
)

// Ports of the accepting cases of provider-utils secure-json-parse.test.ts.
// TS toStrictEqual(JSON.parse(text)) is a decode into `any`; the expected
// values are what JSON.parse gives (numbers are float64 in Go).
func TestTSPortUT1SecureJSONParseAccepts(t *testing.T) {
	for _, row := range []struct {
		name, text string
		want       any
	}{
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > parses object string
		{"object string", `{"a": 5, "b": 6}`, map[string]any{"a": float64(5), "b": float64(6)}},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > parses null string
		{"null string", `null`, nil},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > parses 0 string
		{"0 string", `0`, float64(0)},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > parses string string
		{"string string", `"X"`, "X"},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > allows constructor property with non-object value
		{"constructor property with non-object value", `{ "constructor": "string value" }`, map[string]any{"constructor": "string value"}},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > allows constructor property with null value
		{"constructor property with null value", `{ "constructor": null }`, map[string]any{"constructor": nil}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := securejson.Check([]byte(row.text)); err != nil {
				t.Fatalf("Check error = %v, want nil", err)
			}
			var got any
			if err := securejson.Unmarshal([]byte(row.text), &got); err != nil {
				t.Fatalf("Unmarshal error = %v", err)
			}
			if !reflect.DeepEqual(got, row.want) {
				t.Fatalf("Unmarshal = %#v, want %#v", got, row.want)
			}
		})
	}
}

// The escaped inputs of the four TS "unicode-escaped" error cases, verbatim:
// the JSON text holds backslash-u escapes (the existing port in
// ts_port_secure_json_parse_test.go feeds the unescaped key instead).
func TestTSPortUT1SecureJSONParseRejectsEscapedKeys(t *testing.T) {
	for name, text := range map[string]string{
		"unicode-escaped __proto__":         `{ "__proto__": { "isAdmin": true } }`,
		"fully unicode-escaped __proto__":   `{ "__proto__": { "isAdmin": true } }`,
		"unicode-escaped constructor":       `{ "constructor": { "prototype": { "isAdmin": true } } }`,
		"fully unicode-escaped constructor": `{ "constructor": { "prototype": { "isAdmin": true } } }`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := securejson.Check([]byte(text)); !errors.Is(err, securejson.ErrForbiddenPrototype) {
				t.Errorf("Check error = %v, want ErrForbiddenPrototype", err)
			}
			var v any
			if err := securejson.Unmarshal([]byte(text), &v); !errors.Is(err, securejson.ErrForbiddenPrototype) {
				t.Errorf("Unmarshal error = %v (value %v), want ErrForbiddenPrototype", err, v)
			}
		})
	}
}
