package securejson

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// Expected verdicts follow TS secureJsonParse's filter()
// (packages/provider-utils/src/secure-json-parse.ts:48-67): reject an object
// with an own `__proto__` key (line 57) or an own `constructor` that is a
// non-null object with an own `prototype` key (lines 62-65), at any depth, and
// throw SyntaxError('Object contains forbidden prototype property') (lines
// 58, 67). Error text format: packages/provider/src/errors/json-parse-error.ts:17-19.

const wantMsg = "Object contains forbidden prototype property"

func nested(depth int, inner string) string {
	return strings.Repeat(`{"a":`, depth) + inner + strings.Repeat(`}`, depth)
}

var checkCases = []struct {
	name      string
	in        string
	forbidden bool
}{
	// forbidden
	{"proto top level", `{"__proto__":{"x":1}}`, true},
	{"proto null value", `{"__proto__":null}`, true},
	{"proto nested object", `{"a":{"b":{"__proto__":1}}}`, true},
	{"proto in array element", `[1,{"__proto__":1}]`, true},
	{"proto in nested array", `{"a":[[{"__proto__":1}]]}`, true},
	{"proto after benign keys", `{"a":1,"b":2,"__proto__":3}`, true},
	{"proto duplicate key", `{"__proto__":1,"__proto__":2}`, true},
	{"proto escaped underscore", `{"__proto__":1}`, true},
	{"proto fully escaped", `{"__proto__":1}`, true},
	{"proto upper-case hex escape", `{"__proto__":1}`, true},
	{"proto with whitespace", " {\n\t\"__proto__\" :\r\n 1 } ", true},
	{"constructor.prototype", `{"constructor":{"prototype":{}}}`, true},
	{"constructor.prototype null", `{"constructor":{"prototype":null}}`, true},
	{"constructor.prototype nested", `{"a":[{"constructor":{"prototype":1}}]}`, true},
	{"constructor.prototype extra keys", `{"constructor":{"x":1,"prototype":2},"y":3}`, true},
	{"escaped constructor", `{"constructor":{"prototype":1}}`, true},
	{"escaped prototype", `{"constructor":{"prototype":1}}`, true},
	{"deep but within limit", nested(9990, `{"__proto__":1}`), true},

	// allowed
	{"empty object", `{}`, false},
	{"empty array", `[]`, false},
	{"plain object", `{"a":1,"b":[1,2,{"c":null}]}`, false},
	{"scalars", `1`, false},
	{"null", `null`, false},
	{"string value proto", `{"a":"__proto__"}`, false},
	{"string value constructor.prototype", `{"a":"constructor","b":"prototype"}`, false},
	{"top-level string", `"__proto__"`, false},
	{"proto in array of strings", `["__proto__","constructor"]`, false},
	{"upper-case PROTO", `{"__PROTO__":1}`, false},
	{"mixed-case Proto", `{"__Proto__":1}`, false},
	{"single underscore", `{"_proto_":1}`, false},
	{"proto prefix", `{"__proto__x":1}`, false},
	{"Constructor wrong case", `{"Constructor":{"prototype":1}}`, false},
	{"constructor without prototype", `{"constructor":{"x":1}}`, false},
	{"constructor null", `{"constructor":null}`, false},
	{"constructor string", `{"constructor":"prototype"}`, false},
	{"constructor number", `{"constructor":1}`, false},
	{"constructor array", `{"constructor":[{"prototype":1}]}`, false},
	{"constructor empty object", `{"constructor":{}}`, false},
	{"Prototype wrong case", `{"constructor":{"Prototype":1}}`, false},
	{"prototype without constructor", `{"prototype":1}`, false},
	{"prototype sibling of constructor", `{"constructor":1,"prototype":1}`, false},
	{"constructor deeper than one level", `{"constructor":{"a":{"prototype":1}}}`, false},
	{"escape that is not proto", `{"a":"A"}`, false},
	{"later duplicate overwrites forbidden value", `{"a":{"__proto__":1},"a":2}`, false},
	{"unicode text", `{"k":"é 😀"}`, false},
	// Invalid JSON is not this function's error: the caller's decode reports it.
	{"invalid json with proto", `{"__proto__":`, false},
	{"invalid json garbage", `not json __proto__`, false},
	{"empty input", ``, false},
}

func TestCheck(t *testing.T) {
	for _, tt := range checkCases {
		t.Run(tt.name, func(t *testing.T) {
			err := Check([]byte(tt.in))
			if tt.forbidden {
				if !errors.Is(err, ErrForbiddenPrototype) {
					t.Fatalf("Check(%.80s) = %v, want ErrForbiddenPrototype", tt.in, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check(%.80s) = %v, want nil", tt.in, err)
			}
		})
	}
}

func TestCheckNilInput(t *testing.T) {
	if err := Check(nil); err != nil {
		t.Fatalf("Check(nil) = %v", err)
	}
}

func TestErrForbiddenPrototypeText(t *testing.T) {
	if ErrForbiddenPrototype == nil || ErrForbiddenPrototype.Error() != wantMsg {
		t.Fatalf("ErrForbiddenPrototype = %v, want %q", ErrForbiddenPrototype, wantMsg)
	}
	if !errors.Is(jsonexact.ErrForbiddenPrototype, ErrForbiddenPrototype) {
		t.Fatal("the harness error must be the shared one, so errors.Is works across packages")
	}
}

// Arrays and objects at the nesting limit of encoding/json (10000) are still
// scanned; deeper text is invalid for the decoder, so Check leaves it to the
// caller's own decode, which must fail rather than fill the target.
func TestDeepNesting(t *testing.T) {
	t.Run("within limit and forbidden", func(t *testing.T) {
		if err := Check([]byte(nested(5000, `{"__proto__":1}`))); !errors.Is(err, ErrForbiddenPrototype) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("within limit and benign", func(t *testing.T) {
		if err := Check([]byte(nested(5000, `{"b":1}`))); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("beyond decoder limit is not accepted by Unmarshal", func(t *testing.T) {
		in := []byte(nested(20000, `{"__proto__":1}`))
		var v any
		if err := Unmarshal(in, &v); err == nil {
			t.Fatal("Unmarshal accepted a payload nested beyond the decoder limit that holds __proto__")
		}
		if v != nil {
			t.Fatalf("target filled: %T", v)
		}
	})
}

func TestCheckLargeBenignPayload(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := 0; i < 5000; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"constructor":"x","name":"__proto__"}`, i)
	}
	b.WriteString(`]}`)
	if err := Check([]byte(b.String())); err != nil {
		t.Fatalf("err = %v", err)
	}
	// One forbidden key at the very end of a large payload is still found.
	bad := strings.TrimSuffix(b.String(), `]}`) + `,{"__proto__":1}]}`
	if err := Check([]byte(bad)); !errors.Is(err, ErrForbiddenPrototype) {
		t.Fatalf("err = %v", err)
	}
}

type target struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestUnmarshalFillsTarget(t *testing.T) {
	var got target
	if err := Unmarshal([]byte(`{"name":"x","count":3}`), &got); err != nil {
		t.Fatal(err)
	}
	if got != (target{"x", 3}) {
		t.Fatalf("got %+v", got)
	}
}

// Object keys match struct fields exactly (as the zod schema after TS
// safeParseJSON does), so a differently cased key fills no field.
func TestUnmarshalKeysMatchExactly(t *testing.T) {
	var got target
	if err := Unmarshal([]byte(`{"NAME":"x","Count":3}`), &got); err != nil {
		t.Fatal(err)
	}
	if got != (target{}) {
		t.Fatalf("wrong-case keys filled fields: %+v", got)
	}
}

func TestUnmarshalRejectsForbiddenBeforeFilling(t *testing.T) {
	tests := []struct{ name, in string }{
		{"proto", `{"name":"x","__proto__":{"count":9}}`},
		{"constructor.prototype", `{"name":"x","constructor":{"prototype":{}}}`},
		{"nested", `{"name":"x","extra":[{"__proto__":1}]}`},
		{"escaped", `{"name":"x","__proto__":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := target{Name: "keep", Count: 7}
			err := Unmarshal([]byte(tt.in), &got)
			if !errors.Is(err, ErrForbiddenPrototype) {
				t.Fatalf("err = %v, want ErrForbiddenPrototype", err)
			}
			var jpe *jsonexact.JSONParseError
			if !errors.As(err, &jpe) {
				t.Fatalf("err %T is not a JSONParseError", err)
			}
			wantText := "JSON parsing failed: Text: " + tt.in + ".\nError message: SyntaxError: " + wantMsg
			if err.Error() != wantText {
				t.Fatalf("message = %q, want %q", err.Error(), wantText)
			}
			if got != (target{Name: "keep", Count: 7}) {
				t.Fatalf("target modified before rejection: %+v", got)
			}
		})
	}
}

func TestUnmarshalInvalidAndMismatchedInput(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ``},
		{"truncated", `{"name":`},
		{"not json", `hello`},
		{"wrong type", `{"name":5}`},
		{"trailing data", `{"name":"x"} {"name":"y"}`},
		{"array for struct", `[1]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got target
			err := Unmarshal([]byte(tt.in), &got)
			if err == nil {
				t.Fatalf("Unmarshal(%q) = nil, want error", tt.in)
			}
			if errors.Is(err, ErrForbiddenPrototype) {
				t.Fatalf("plain invalid input reported as forbidden prototype: %v", err)
			}
		})
	}
}

func TestUnmarshalIntoMapAndInterface(t *testing.T) {
	var m map[string]any
	if err := Unmarshal([]byte(`{"a":[1,"__proto__"],"constructor":"c"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m["constructor"] != "c" {
		t.Fatalf("m = %v", m)
	}
	var v any
	if err := Unmarshal([]byte(`{"__proto__":1}`), &v); !errors.Is(err, ErrForbiddenPrototype) {
		t.Fatalf("err = %v", err)
	}
	if v != nil {
		t.Fatalf("v = %v", v)
	}
}
