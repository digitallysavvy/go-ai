package telemetry

import (
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"reflect"
	"strings"
	"testing"
	"time"
)

const r116vSecret = "r116v-SECRET"

func r116vPtrN(v reflect.Value, n int) reflect.Value {
	for i := 0; i < n; i++ {
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		v = p
	}
	return v
}

func r116vLeaks(out interface{}) bool {
	b, err := json.Marshal(out)
	if err != nil {
		return false
	}
	return strings.Contains(string(b), r116vSecret)
}

// A tool list held behind any number of pointers, as a struct field or a map
// value, never reaches the output with its credential.
func TestR116verifyrevredactToolListBehindPointers(t *testing.T) {
	tools := []interface{}{map[string]interface{}{"type": "mcp", "server_label": "x", "authorization": r116vSecret}}
	for n := 0; n <= 14; n++ {
		lv := r116vPtrN(reflect.ValueOf(tools), n)
		st := reflect.StructOf([]reflect.StructField{{Name: "Model", Type: reflect.TypeOf(""), Tag: `json:"model"`}, {Name: "Tools", Type: lv.Type(), Tag: `json:"tools"`}})
		body := reflect.New(st).Elem()
		body.Field(1).Set(lv)
		for name, b := range map[string]interface{}{
			"struct":      body.Interface(),
			"struct ptr":  body.Addr().Interface(),
			"map":         map[string]interface{}{"tools": lv.Interface()},
			"list of map": []interface{}{map[string]interface{}{"tools": lv.Interface()}},
		} {
			out, _ := redactBody(b)
			if r116vLeaks(out) {
				t.Errorf("LEAK depth %d %s", n, name)
			}
		}
	}
}

// Double-encoded bodies nested in arrays, strings and JSON lines, at every
// depth, never leak; and the same shapes around a body without credentials come
// out byte for byte as they went in (no over-redaction).
func TestR116verifyrevredactNestedSpellings(t *testing.T) {
	secretBody := `{"model":"m","tools":[{"type":"mcp","server_label":"x","authorization":"` + r116vSecret + `"}]}`
	plainBodies := []string{
		`{"model":"m","tools":[{"type":"function","name":"f","parameters":{"type":"object"}}]}`,
		`{"model":"m","tools":[{"type":"mcp","server_label":"x"}],"input":"[DONE]"}`,
		`{"model":"m","messages":[{"role":"user","content":"[1,2,3]"},{"role":"user","content":"{\"a\":1}"}]}`,
		`{"input":["a","[b]","{c}","\"d\"",1,null,true,["e"]]}`,
		`["[DONE]","prose",""," ","[","\"",1,[["x"]]]`,
	}
	enc := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	forms := map[string]func(string) string{
		"str":    enc,
		"arr":    func(s string) string { return "[" + s + "]" },
		"arrstr": func(s string) string { return "[" + enc(s) + "]" },
		"arr2":   func(s string) string { return `["x",` + s + `,1,null]` },
		"jsonl":  func(s string) string { return s + "\n" + s + "\n" },
	}
	names := []string{"str", "arr", "arrstr", "arr2", "jsonl"}
	run := func(body string, secret bool) {
		maxDepth := 4
		if !secret {
			maxDepth = 2 // past the string-opening limit a JSON string is replaced
		}
		for depth := 1; depth <= maxDepth; depth++ {
			var rec func(prefix []string, d int)
			rec = func(prefix []string, d int) {
				if d == 0 {
					for _, n := range prefix[min(1, len(prefix)):] {
						if n == "jsonl" {
							return // JSON lines only as the outermost text
						}
					}
					variants := []string{""}
					if len(prefix) < 4 {
						variants = append(variants, "sse")
					}
					for _, top := range variants {
						s := body
						for i := len(prefix) - 1; i >= 0; i-- {
							s = forms[prefix[i]](s)
						}
						if top == "sse" {
							s = "data: " + s + "\n\n"
							if strings.Contains(s, "\n\n") && strings.Count(s, "\n") > 2 {
								continue // a multi-line payload is not one SSE data line
							}
						}
						for _, kind := range []string{"string", "bytes", "raw"} {
							var in interface{} = s
							switch kind {
							case "bytes":
								in = []byte(s)
							case "raw":
								in = json.RawMessage(s)
							}
							out, _ := redactBody(in)
							var o string
							switch x := out.(type) {
							case string:
								o = x
							case []byte:
								o = string(x)
							case json.RawMessage:
								o = string(x)
							}
							if secret && strings.Contains(o, r116vSecret) {
								t.Errorf("LEAK %v %s %s: %.160s", prefix, top, kind, s)
							}
							if !secret && o != s {
								t.Errorf("OVER-REDACTED %v %s %s:\n in  %.200s\n out %.200s", prefix, top, kind, s, o)
							}
						}
					}
					return
				}
				for _, n := range names {
					rec(append(append([]string(nil), prefix...), n), d-1)
				}
			}
			rec(nil, depth)
		}
	}
	run(secretBody, true)
	for _, b := range plainBodies {
		run(b, false)
	}
}

// Redaction cost stays near linear (and bounded) on large, deep, wide and
// shared inputs, and never passes a value on unread when it gives up.
func TestR116verifyrevredactCost(t *testing.T) {
	secretTool := `{"type":"mcp","server_label":"x","authorization":"` + r116vSecret + `"}`
	enc := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	bodyWith := func(tool string) string { return `{"model":"m","tools":[` + tool + `]}` }
	cases := map[string]string{}
	// deep arrays around a body
	for _, d := range []int{100, 2500} { // 2500 levels is a 5 KB body
		cases["deep arrays "+strings.Repeat("x", 0)+string(rune('0'+d%10))+"/"+r116vItoa(d)] = strings.Repeat("[", d) + bodyWith(secretTool) + strings.Repeat("]", d)
	}
	// wide arrays of double-encoded plain bodies, one secret at the end
	plain := enc(bodyWith(`{"type":"function","name":"f"}`))
	cases["wide strings"] = "[" + strings.Repeat(plain+",", 2000) + enc(bodyWith(secretTool)) + "]"
	cases["wide objects"] = "[" + strings.Repeat(bodyWith(`{"type":"function","name":"f"}`)+",", 2000) + bodyWith(secretTool) + "]"
	// deep arrays of plain (no secret): scan cost
	cases["deep plain"] = strings.Repeat("[", 2500) + `"x"` + strings.Repeat("]", 2500)
	cases["deep plain obj"] = strings.Repeat("[", 2500) + bodyWith(`{"type":"function","name":"f"}`) + strings.Repeat("]", 2500)
	// deep strings in strings in arrays
	inner := bodyWith(secretTool)
	for i := 0; i < 3; i++ {
		inner = "[" + enc(inner) + "]"
	}
	cases["array string nest"] = inner
	for name, in := range cases {
		start := time.Now()
		out, _ := redactBody(in)
		el := time.Since(start)
		o, _ := out.(string)
		leak := strings.Contains(o, r116vSecret)
		t.Logf("%-28s in=%8d bytes %8v leak=%v", name, len(in), el, leak)
		if leak && !strings.HasPrefix(name, "deep arrays") {
			t.Errorf("LEAK %s", name)
		}
		if leak {
			t.Errorf("LEAK %s", name)
		}
		limit := time.Second // the cubic code took 3 s for the 2500-level body, the fixed code 0.03 s
		if raceBuild {
			limit *= 10
		}
		if el > limit {
			t.Errorf("SLOW %s %v", name, el)
		}
	}
}

func r116vItoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// A shared-value ladder (every level holds the level below twice: 2^k paths
// over k nodes) reaches redaction in a list body, a typed list, a tools value,
// a gateway requests value and the double-encoded forms, and every entry
// finishes in bounded time, by replacing the value or by passing a plain one.
func TestR116verifyrevredactLadderShapesBounded(t *testing.T) {
	limit := 40 * time.Second
	if raceBuild {
		limit *= 5
	}
	for _, l := range adversarial.Ladders {
		for _, k := range []int{40} {
			ladder := l.Build(k)
			holders := map[string]interface{}{
				"list body":          []interface{}{ladder},
				"typed list":         []interface{}{ladder, ladder},
				"top level":          ladder,
				"map with tools":     map[string]interface{}{"model": "m", "tools": ladder},
				"map with tools ptr": map[string]interface{}{"model": "m", "tools": &ladder},
				"requests":           map[string]interface{}{"requests": []interface{}{map[string]interface{}{"options": ladder}}},
				"providerOptions":    map[string]interface{}{"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{"byok": ladder}}},
			}
			for name, body := range holders {
				l, k, name, body := l, k, name, body
				if raceBuild && (l.Name != "slice" || (name != "typed list" && name != "providerOptions")) {
					continue // each walk is about 2 s of reflection work; under -race the subset keeps the run short
				}
				t.Run(l.Name+"/"+itoaV(k)+"/"+name, func(t *testing.T) {
					done := make(chan struct{})
					go func() {
						defer close(done)
						redactBody(body)
					}()
					select {
					case <-done:
					case <-time.After(limit):
						t.Errorf("not finished in %v (exponential walk)", limit)
					}
				})
			}
		}
	}
}

func itoaV(n int) string { return r116vItoa(n) }

// Redaction contract (owner ruling, round 116): text that starts like JSON
// (`{`, `[` or `"` after space) and is held where a body is expected is read, not
// trusted. (a) A list element string that starts with `{` and does not decode may
// be truncated JSON holding a credential: it is replaced, like the top-level
// rule. (b) A string that is still valid JSON after maxStringUnwrap openings is
// replaced, never passed on unread. Text that starts with `[` or a quote and does
// not decode is prose and is kept.
func TestR116verifyrevredactFailClosedContract(t *testing.T) {
	in := `["[DONE]","{","{\"authorization\":\"` + r116vSecret + `"]`
	out, changed := redactBody(in)
	s, _ := out.(string)
	if !changed || strings.Contains(s, r116vSecret) {
		t.Fatalf("truncated JSON element kept: %q", s)
	}
	if !strings.Contains(s, "[DONE]") {
		t.Errorf("prose element lost: %q", s)
	}
	if strings.Count(s, redactedToolValue) != 2 {
		t.Errorf("want both undecodable `{` elements replaced: %q", s)
	}
	// (b) one opening past the limit
	body := `{"model":"m"}`
	enc := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	nested := body
	for i := 0; i <= maxStringUnwrap; i++ {
		nested = enc(nested)
	}
	out, changed = redactBody(nested)
	if !changed || out.(string) != `"`+redactedToolValue+`"` && !strings.Contains(out.(string), redactedToolValue) {
		t.Errorf("string nested past the limit passed on: %q", out)
	}
}
