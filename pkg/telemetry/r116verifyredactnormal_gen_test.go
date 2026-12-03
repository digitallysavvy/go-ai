package telemetry

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const r116vrnM = "SECRETMARKERxyz987"

// templates: a body (JSON text) with the marker at a credential position.
func r116vrnTemplates() map[string]string {
	m := r116vrnM
	return map[string]string{
		"mcp":     `{"model":"m","tools":[{"type":"function","name":"f"},{"type":"mcp","server_label":"x","authorization":"` + m + `"}]}`,
		"mcphdr":  `{"tools":[{"type":"mcp","headers":{"X-A":"` + m + `"}}]}`,
		"byok":    `{"providerOptions":{"gateway":{"byok":{"openai":[{"apiKey":"` + m + `"}]}}}}`,
		"batch":   `{"requests":[{"options":{"providerOptions":{"gateway":{"byok":{"a":"` + m + `"}}}}}]}`,
		"ci":      `{"tools":[{"type":"code_interpreter","container":{"network_policy":{"domain_secrets":[{"domain":"d","value":"` + m + `"}]}}}]}`,
		"idargs":  `{"tools":[{"type":"provider-defined","id":"openai.mcp","args":{"authorization":"` + m + `"}}]}`,
		"unicode": `{"tools":[{"type":"mcp","authorization":"` + m + `<&> é"}]}`,
	}
}

// key respellings (JSON text level)
func r116vrnRespell(s string) []string {
	out := []string{s}
	for _, k := range []string{"tools", "requests", "providerOptions", "authorization", "type", "mcp"} {
		q := `"` + k + `"`
		if !strings.Contains(s, q) {
			continue
		}
		esc := func(hexUpper bool) string {
			var b strings.Builder
			for i := 0; i < len(k); i++ {
				if i%2 == 0 {
					if hexUpper {
						fmt.Fprintf(&b, `\u%04X`, k[i])
					} else {
						fmt.Fprintf(&b, `\u%04x`, k[i])
					}
				} else {
					b.WriteByte(k[i])
				}
			}
			return b.String()
		}
		out = append(out, strings.ReplaceAll(s, q, `"`+esc(false)+`"`), strings.ReplaceAll(s, q, `"`+esc(true)+`"`))
	}
	// value-level escapes of slash
	out = append(out, strings.ReplaceAll(s, `"`, `"`))
	return out
}

type r116vrnWrap struct {
	name string
	f    func(s string) interface{}
}

func r116vrnStrWrap(s string) string { b, _ := json.Marshal(s); return string(b) }

func r116vrnSSE(payload, term, sep string, bom bool) string {
	p := ""
	if bom {
		p = "\xef\xbb\xbf"
	}
	return p + "event: x" + term + "id: 1" + term + "retry: 5" + term + ": comment" + term + "data" + sep + payload + term + term + "data: [DONE]" + term + term
}

type r116vrnText struct {
	name string
	f    func(s string) string
}

func r116vrnTextLayers() []r116vrnText {
	return []r116vrnText{
		{"plain", func(s string) string { return s }},
		{"indent", func(s string) string {
			var v interface{}
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber()
			if d.Decode(&v) != nil {
				return s
			}
			b, _ := json.MarshalIndent(v, "", "  ")
			return string(b)
		}},
		{"ws+bom", func(s string) string { return "\xef\xbb\xbf \n\t" + s + "\n  " }},
		{"jsonlines", func(s string) string { return `{"a":1}` + "\n\n" + s + "\n" + `{"b":2}` }},
		{"concat", func(s string) string { return s + s }},
		{"concat-ws", func(s string) string { return `{"x":1}  ` + s }},
		{"sse-lf", func(s string) string { return r116vrnSSE(s, "\n", ": ", false) }},
		{"sse-crlf", func(s string) string { return r116vrnSSE(s, "\r\n", ": ", false) }},
		{"sse-cr", func(s string) string { return r116vrnSSE(s, "\r", ": ", false) }},
		{"sse-nospace", func(s string) string { return r116vrnSSE(s, "\n", ":", false) }},
		{"sse-2space", func(s string) string { return r116vrnSSE(s, "\n", ":  ", false) }},
		{"sse-tab", func(s string) string { return r116vrnSSE(s, "\n", ":\t", false) }},
		{"sse-bom", func(s string) string { return r116vrnSSE(s, "\n", ": ", true) }},
		{"sse-multiline", func(s string) string {
			// split payload at the first comma into two data lines
			i := strings.Index(s, ",")
			if i < 0 || strings.Contains(s[:i], `"`) && strings.Count(s[:i], `"`)%2 == 1 {
				return r116vrnSSE(s, "\n", ": ", false)
			}
			return "data: " + s[:i] + "\ndata: " + s[i:] + "\n\n"
		}},
		{"sse-ev-final-noterm", func(s string) string { return "data: " + s }},
		{"str1", func(s string) string { return r116vrnStrWrap(s) }},
		{"str2", func(s string) string { return r116vrnStrWrap(r116vrnStrWrap(s)) }},
		{"str3", func(s string) string { return r116vrnStrWrap(r116vrnStrWrap(r116vrnStrWrap(s))) }},
		{"str-sse", func(s string) string { return r116vrnStrWrap(r116vrnSSE(s, "\n", ": ", false)) }},
		{"str-sse-str", func(s string) string { return r116vrnStrWrap(r116vrnSSE(r116vrnStrWrap(s), "\n", ": ", false)) }},
		{"sse-str", func(s string) string { return r116vrnSSE(r116vrnStrWrap(s), "\n", ": ", false) }},
		{"str-jsonlines", func(s string) string { return r116vrnStrWrap(`{"a":1}` + "\n" + s) }},
		{"list", func(s string) string { return "[" + s + "]" }},
		{"list-list", func(s string) string { return "[[" + s + "],1]" }},
		{"list-str", func(s string) string { return "[" + r116vrnStrWrap(s) + "]" }},
		{"list-sse", func(s string) string { return "[" + r116vrnStrWrap(r116vrnSSE(s, "\n", ": ", false)) + "]" }},
	}
}

type r116vrnGo struct {
	name string
	f    func(s string) interface{}
}
type r116vrnNamedStr string
type r116vrnNamedBytes []byte

func r116vrnGoWraps() []r116vrnGo {
	return []r116vrnGo{
		{"string", func(s string) interface{} { return s }},
		{"bytes", func(s string) interface{} { return []byte(s) }},
		{"raw", func(s string) interface{} { return json.RawMessage(s) }},
		{"named-str", func(s string) interface{} { return r116vrnNamedStr(s) }},
		{"named-bytes", func(s string) interface{} { return r116vrnNamedBytes(s) }},
		{"ptr-str", func(s string) interface{} { return &s }},
		{"ptr-ptr-str", func(s string) interface{} { p := &s; return &p }},
		{"ptr-bytes", func(s string) interface{} { b := []byte(s); return &b }},
		{"ptr-raw", func(s string) interface{} { r := json.RawMessage(s); return &r }},
		{"list-str", func(s string) interface{} { return []interface{}{s} }},
		{"list-bytes", func(s string) interface{} { return []interface{}{[]byte(s)} }},
		{"list-raw", func(s string) interface{} { return []interface{}{json.RawMessage(s)} }},
		{"list-list-bytes", func(s string) interface{} { return []interface{}{[]interface{}{[]byte(s)}} }},
		{"strlist", func(s string) interface{} { return []string{s} }},
		{"b64-str-list", func(s string) interface{} { return []interface{}{base64.StdEncoding.EncodeToString([]byte(s))} }},
		{"b64url-str-list", func(s string) interface{} { return []interface{}{base64.URLEncoding.EncodeToString([]byte(s))} }},
		{"b64raw-str-list", func(s string) interface{} { return []interface{}{base64.RawStdEncoding.EncodeToString([]byte(s))} }},
		{"b64rawurl-str-list", func(s string) interface{} { return []interface{}{base64.RawURLEncoding.EncodeToString([]byte(s))} }},
		{"b64-str", func(s string) interface{} { return base64.StdEncoding.EncodeToString([]byte(s)) }},
		{"b64-named", func(s string) interface{} { return r116vrnNamedStr(base64.StdEncoding.EncodeToString([]byte(s))) }},
		{"bytes-in-bytes-list", func(s string) interface{} { return [][]byte{[]byte(s)} }},
	}
}

// strings reachable in an output value, with base64 / layered decoding.
func r116vrnLeaks(out interface{}) bool {
	var texts []string
	var walk func(rv reflect.Value, d int)
	walk = func(rv reflect.Value, d int) {
		if !rv.IsValid() || d > 40 {
			return
		}
		switch rv.Kind() {
		case reflect.String:
			texts = append(texts, rv.String())
		case reflect.Interface, reflect.Pointer:
			if !rv.IsNil() {
				walk(rv.Elem(), d+1)
			}
		case reflect.Slice:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				texts = append(texts, string(rv.Bytes()))
				return
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), d+1)
			}
		case reflect.Map:
			for it := rv.MapRange(); it.Next(); {
				walk(it.Key(), d+1)
				walk(it.Value(), d+1)
			}
		case reflect.Struct:
			for i := 0; i < rv.NumField(); i++ {
				if rv.Type().Field(i).IsExported() {
					walk(rv.Field(i), d+1)
				}
			}
		}
	}
	walk(reflect.ValueOf(out), 0)
	var has func(s string, depth int) bool
	has = func(s string, depth int) bool {
		if strings.Contains(s, r116vrnM) {
			return true
		}
		if depth > 4 || len(s) < 8 {
			return false
		}
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
			if b, err := enc.DecodeString(strings.TrimSpace(s)); err == nil && has(string(b), depth+1) {
				return true
			}
		}
		// base64 tokens embedded in JSON text
		for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '/' || r == '-' || r == '_' || r == '=')
		}) {
			if len(tok) >= 16 && tok != s {
				for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
					if b, err := enc.DecodeString(tok); err == nil && has(string(b), depth+1) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, s := range texts {
		if has(s, 0) {
			return true
		}
	}
	return false
}

// Property L: for every template x respelling x text layer x Go holder, the
// marker is gone from the redacted output.
func TestR116verifyredactnormalLeakMatrix(t *testing.T) {
	n, bad := 0, 0
	seen := map[string]bool{}
	for tn, tpl := range r116vrnTemplates() {
		for ri, rs := range r116vrnRespell(tpl) {
			for _, tl := range r116vrnTextLayers() {
				txt := tl.f(rs)
				for _, gw := range r116vrnGoWraps() {
					n++
					v := gw.f(txt)
					out, _ := redactBody(v)
					if r116vrnLeaks(out) {
						bad++
						key := tl.name + "/" + gw.name
						if !seen[key] {
							seen[key] = true
							t.Logf("LEAK tpl=%s respell=%d text=%s go=%s\n in=%.200q\n out=%.200q", tn, ri, tl.name, gw.name, txt, fmt.Sprint(out))
						}
					}
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d combos leak (%d distinct text/go pairs)", bad, n, len(seen))
	}
}

var _ = bytes.Equal
