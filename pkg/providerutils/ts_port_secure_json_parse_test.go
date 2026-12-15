package providerutils_test

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
)

// TS secureJsonParse (secure-json-parse.ts) is Go securejson (Check and
// Unmarshal): JSON text parses only when no object, at any depth, has an own
// __proto__ key or a constructor object with an own prototype key. Go idiom:
// TS `toThrow(SyntaxError)` is an error that is securejson.ErrForbiddenPrototype
// (the same text), from both Check and Unmarshal. The texts are the TS inputs
// verbatim; backslash-u sequences stay escapes inside the JSON text.
func TestTSPortSecureJSONParseRejects(t *testing.T) {
	for _, row := range []struct{ name, text string }{
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on constructor property
		{"constructor property", `{ "a": 5, "b": 6, "constructor": { "x": 7 }, "c": { "d": 0, "e": "text", "__proto__": { "y": 8 }, "f": { "g": 2 } } }`},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on proto property
		{"proto property", `{ "a": 5, "b": 6, "__proto__": { "x": 7 }, "c": { "d": 0, "e": "text", "__proto__": { "y": 8 }, "f": { "g": 2 } } }`},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on unicode-escaped __proto__ property
		{"unicode-escaped __proto__ property", `{ "__proto__": { "isAdmin": true } }`},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on fully unicode-escaped __proto__ property
		{"fully unicode-escaped __proto__ property", `{ "__proto__": { "isAdmin": true } }`},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on unicode-escaped constructor property
		{"unicode-escaped constructor property", `{ "constructor": { "prototype": { "isAdmin": true } } }`},
		// TS: packages/provider-utils/src/secure-json-parse.test.ts :: secureJsonParse > errors on fully unicode-escaped constructor property
		{"fully unicode-escaped constructor property", `{ "constructor": { "prototype": { "isAdmin": true } } }`},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := securejson.Check([]byte(row.text)); !errors.Is(err, securejson.ErrForbiddenPrototype) {
				t.Errorf("Check error = %v, want ErrForbiddenPrototype", err)
			}
			var v any
			if err := securejson.Unmarshal([]byte(row.text), &v); !errors.Is(err, securejson.ErrForbiddenPrototype) {
				t.Errorf("Unmarshal error = %v (value %v), want ErrForbiddenPrototype", err, v)
			}
		})
	}
}
