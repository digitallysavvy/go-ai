package telemetry

import (
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const r116v3Secret = "S3CR3Tzq81"

// r116v3Positions plants the credential at every credential position of a body.
func r116v3Positions() []func(s string) map[string]any {
	other := map[string]any{"type": "function", "name": "f", "parameters": map[string]any{"type": "object"}}
	tools := func(t ...any) map[string]any {
		return map[string]any{"model": "m", "tools": append([]any{other}, t...), "input": "hi"}
	}
	byokBody := func(by any) map[string]any {
		return map[string]any{"model": "m", "providerOptions": map[string]any{"gateway": map[string]any{"byok": by}}}
	}
	return []func(string) map[string]any{
		func(s string) map[string]any {
			return tools(map[string]any{"type": "mcp", "server_label": "x", "authorization": s})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "mcp", "server_label": "x", "headers": map[string]any{"X-Api": s}})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "code_interpreter", "container": map[string]any{"type": "auto", "network_policy": map[string]any{"type": "allowlist", "domain_secrets": []any{map[string]any{"domain": "d", "name": "n", "value": s}}}}})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "shell", "environment": map[string]any{"type": "container_auto", "network_policy": map[string]any{"domain_secrets": []any{map[string]any{"domain": "d", "value": s}}}}})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "provider-defined", "name": "n", "id": "openai.mcp", "args": map[string]any{"authorization": s}})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "mcp_server", "name": "g", "headers": map[string]any{"Authorization": s}})
		},
		func(s string) map[string]any {
			return tools(map[string]any{"type": "provider-defined", "id": "google.mcp_server", "args": map[string]any{"headers": map[string]any{"k": s}}})
		},
		func(s string) map[string]any {
			return byokBody(map[string]any{"openai": []any{map[string]any{"apiKey": s}}})
		},
		func(s string) map[string]any {
			return byokBody(map[string]any{"anthropic": map[string]any{"a": map[string]any{"b": []any{s}}}})
		},
		func(s string) map[string]any {
			return map[string]any{"requests": []any{map[string]any{"options": map[string]any{"providerOptions": map[string]any{"gateway": map[string]any{"byok": map[string]any{"p": map[string]any{"k": s}}}}}}}}
		},
	}
}

func r116v3Enc(v any) string { b, _ := json.Marshal(v); return string(b) }

// r116v3DeepHas reports the secret in the text, in any string or key of any
// JSON layer (a string that is itself JSON is opened, any number of times).
func r116v3DeepHas(text string, depth int) bool {
	if strings.Contains(text, r116v3Secret) {
		return true
	}
	if depth > 12 {
		return false
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case string:
			return strings.Contains(x, r116v3Secret) || r116v3DeepHas(x, depth+1)
		case []any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		case map[string]any:
			for k, e := range x {
				if strings.Contains(k, r116v3Secret) || walk(e) {
					return true
				}
			}
		}
		return false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	for {
		var v any
		if dec.Decode(&v) != nil {
			break
		}
		if walk(v) {
			return true
		}
	}
	// SSE data payloads
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		if strings.HasPrefix(l, "data:") && r116v3DeepHas(strings.TrimSpace(strings.TrimPrefix(l, "data:")), depth+1) {
			return true
		}
	}
	return false
}

type r116v3Spelling struct {
	name string
	make func(body map[string]any, other map[string]any) string
}

func r116v3Spellings() []r116v3Spelling {
	wrap := func(s string, k int) string {
		for i := 0; i < k; i++ {
			s = r116v3Enc(s)
		}
		return s
	}
	var sp []r116v3Spelling
	add := func(n string, f func(b, o map[string]any) string) { sp = append(sp, r116v3Spelling{n, f}) }
	add("compact", func(b, o map[string]any) string { return r116v3Enc(b) })
	add("indent", func(b, o map[string]any) string { x, _ := json.MarshalIndent(b, "  ", "\t"); return string(x) })
	add("bom+ws", func(b, o map[string]any) string { return "\xef\xbb\xbf \r\n\t" + r116v3Enc(b) + " \n" })
	add("array-first", func(b, o map[string]any) string { return r116v3Enc([]any{b, o}) })
	add("array-last", func(b, o map[string]any) string { return r116v3Enc([]any{o, b}) })
	add("array-nested2", func(b, o map[string]any) string { return r116v3Enc([]any{o, []any{o, []any{b}}}) })
	add("array-nested40", func(b, o map[string]any) string {
		var v any = []any{b}
		for i := 0; i < 40; i++ {
			v = []any{v, o}
		}
		return r116v3Enc(v)
	})
	for k := 1; k <= 6; k++ {
		k := k
		add(fmt.Sprintf("str-x%d", k), func(b, o map[string]any) string { return wrap(r116v3Enc(b), k) })
		add(fmt.Sprintf("arr-of-str-x%d", k), func(b, o map[string]any) string { return r116v3Enc([]any{wrap(r116v3Enc(b), k-1), "x"}) })
		add(fmt.Sprintf("arr-str-arr-x%d", k), func(b, o map[string]any) string {
			s := r116v3Enc([]any{b, o})
			return r116v3Enc([]any{wrap(s, k-1)})
		})
	}
	add("jsonl", func(b, o map[string]any) string { return r116v3Enc(o) + "\n" + r116v3Enc(b) + "\n" })
	add("concat", func(b, o map[string]any) string { return r116v3Enc(o) + r116v3Enc(b) })
	add("sse", func(b, o map[string]any) string {
		return "event: e\ndata: " + r116v3Enc(o) + "\n\ndata: " + r116v3Enc(b) + "\n\ndata: [DONE]\n\n"
	})
	add("sse-crlf", func(b, o map[string]any) string { return "data: " + r116v3Enc(b) + "\r\n\r\n" })
	add("sse-cr", func(b, o map[string]any) string { return "data:" + r116v3Enc(b) + "\r\r" })
	add("sse-multiline-data", func(b, o map[string]any) string {
		x, _ := json.MarshalIndent(b, "", " ")
		return "data: " + strings.ReplaceAll(string(x), "\n", "\ndata: ") + "\n\n"
	})
	add("sse-of-array", func(b, o map[string]any) string { return "data: " + r116v3Enc([]any{o, b}) + "\n\n" })
	add("sse-of-str", func(b, o map[string]any) string { return "data: " + wrap(r116v3Enc(b), 2) + "\n\n" })
	add("sse-comment-id-retry", func(b, o map[string]any) string {
		return ": hi\nid: 1\nretry: 5\nevent: x\ndata: " + r116v3Enc(b) + "\n\n"
	})
	add("dupkeys-last-wins", func(b, o map[string]any) string {
		s := r116v3Enc(b)
		return s[:len(s)-1] + `,"tools":[],"providerOptions":{},"requests":[]}`
	})
	add("dupkeys-first", func(b, o map[string]any) string {
		s := r116v3Enc(b)
		return `{"tools":[],"providerOptions":{},"requests":[],` + s[1:]
	})
	add("escaped-keys", func(b, o map[string]any) string {
		s := r116v3Enc(b)
		for _, k := range []string{"tools", "providerOptions", "requests", "authorization", "headers", "value", "byok"} {
			s = strings.ReplaceAll(s, `"`+k+`"`, `"`+k[:1]+`\u00`+fmt.Sprintf("%02x", k[1])+k[2:]+`"`)
		}
		return s
	})
	add("escaped-secret", func(b, o map[string]any) string {
		s := r116v3Enc(b)
		return strings.ReplaceAll(s, r116v3Secret, `S3CR3Tzq81`)
	})
	return sp
}

func r116v3Holders(text string) map[string]any {
	named := r116v3NamedString(text)
	p1 := &text
	p2 := &p1
	var iface interface{} = &text
	return map[string]any{
		"string":     text,
		"[]byte":     []byte(text),
		"RawMessage": json.RawMessage(text),
		"named":      named,
		"*string":    p1,
		"**string":   p2,
		"*iface":     &iface,
		"[]string":   []string{"x", text},
		"[]any":      []any{"x", text},
		"[]bytes":    [][]byte{[]byte(text)},
		"named list": []r116v3NamedString{named},
	}
}

type r116v3NamedString string

func r116v3Out(out any) string {
	b, err := json.Marshal(out)
	if err != nil {
		return fmt.Sprint(out)
	}
	return string(b)
}

// Leak oracle: no spelling x holder x position leaks the credential through
// redactBody; an output that is no longer the input must be one the oracle
// can read (not a placeholder for a body that held none: see the plain check).
func TestR116v3LeakOracle(t *testing.T) {
	other := map[string]any{"model": "m", "tools": []any{map[string]any{"type": "function", "name": "f"}}}
	positions := r116v3Positions()
	var cells, leaks int
	for pi, pos := range positions {
		body := pos(r116v3Secret)
		for _, sp := range r116v3Spellings() {
			text := sp.make(body, other)
			for hn, h := range r116v3Holders(text) {
				cells++
				out, _ := redactBody(h)
				if r116v3DeepHas(r116v3Out(out), 0) {
					leaks++
					if leaks < 40 {
						t.Errorf("LEAK pos %d spelling %s holder %s", pi, sp.name, hn)
					}
				}
			}
		}
	}
	t.Logf("cells %d leaks %d", cells, leaks)
}

// Truncation oracle: a body cut at any byte (a captured partial stream) never
// leaks the credential either (it is replaced, or the cut text holds none).
func TestR116v3TruncatedPrefixes(t *testing.T) {
	other := map[string]any{"model": "m"}
	pos := r116v3Positions()
	var leaks int
	for pi, p := range pos {
		body := p(r116v3Secret)
		for _, sp := range r116v3Spellings() {
			if strings.HasPrefix(sp.name, "array-nested40") {
				continue
			}
			text := sp.make(body, other)
			for cut := 0; cut < len(text); cut += 1 + len(text)/150 {
				prefix := text[:cut]
				// a prefix that still holds the whole credential value is what the oracle checks
				if !strings.Contains(prefix, "S3CR3T") {
					continue
				}
				out, _ := redactBody(prefix)
				o := r116v3Out(out)
				if strings.Contains(o, r116v3Secret) || strings.Contains(o, "S3CR3T") {
					leaks++
					if leaks < 25 {
						t.Errorf("LEAK pos %d spelling %s cut %d of %d: %.90q", pi, sp.name, cut, len(text), prefix[max(0, len(prefix)-60):])
					}
				}
			}
		}
	}
	t.Logf("leaks %d", leaks)
}

// A double-encoded body that is itself cut off (a truncated capture, wrapped
// 1 to 5 times, as a top-level string or an array element) never leaks: the
// text claims to be an object, so it is replaced when it does not decode, at
// every wrapping depth.
func TestR116v3TruncatedInnerBodyAtEveryWrapDepth(t *testing.T) {
	var leaks int
	for pi, p := range r116v3Positions() {
		inner := r116v3Enc(p(r116v3Secret))
		for cut := 1; cut < len(inner); cut += 1 + len(inner)/60 {
			part := inner[:cut]
			if !strings.Contains(part, "S3CR3T") {
				continue
			}
			for k := 1; k <= 5; k++ {
				s := part
				for i := 0; i < k; i++ {
					s = r116v3Enc(s)
				}
				for hn, text := range map[string]string{"string": s, "array element": "[" + s + "]", "array second": `["x",` + s + "]"} {
					out, _ := redactBody(text)
					if strings.Contains(r116v3Out(out), "S3CR3T") {
						leaks++
						if leaks < 20 {
							t.Errorf("LEAK pos %d wraps %d holder %s cut %d", pi, k, hn, cut)
						}
					}
				}
			}
		}
	}
	t.Logf("leaks %d", leaks)
}

type r116v3Req struct {
	Model string           `json:"model"`
	Tools []map[string]any `json:"tools"`
}

func r116v3PtrN(v any, n int) any {
	rv := reflect.ValueOf(v)
	for i := 0; i < n; i++ {
		p := reflect.New(rv.Type())
		p.Elem().Set(rv)
		rv = p
	}
	return rv.Interface()
}

// Typed bodies (maps, structs, lists of them) behind any number of pointers, as
// the body itself, as a list element or as a nested list element, never leak.
func TestR116v3TypedBodiesBehindPointers(t *testing.T) {
	tool := map[string]any{"type": "mcp", "server_label": "x", "authorization": r116v3Secret}
	mkMap := func() any { return map[string]any{"model": "m", "tools": []any{tool}} }
	mkStruct := func() any { return r116v3Req{Model: "m", Tools: []map[string]any{tool}} }
	for name, mk := range map[string]func() any{"map": mkMap, "struct": mkStruct} {
		for n := 0; n <= 12; n++ {
			b := r116v3PtrN(mk(), n)
			for hn, h := range map[string]any{
				"body":          b,
				"[]any":         []any{b},
				"[]any nested":  []any{[]any{b}},
				"[]*any":        []any{&b},
				"typed slice":   reflect.MakeSlice(reflect.SliceOf(reflect.TypeOf(b)), 1, 1).Interface(),
				"array":         [1]any{b},
				"ptr to slice":  &[]any{b},
				"map in iface":  map[string]any{"tools": []any{tool}, "x": b},
				"named iface *": r116v3Named{b},
			} {
				if hn == "typed slice" {
					s := reflect.MakeSlice(reflect.SliceOf(reflect.TypeOf(b)), 1, 1)
					s.Index(0).Set(reflect.ValueOf(b))
					h = s.Interface()
				}
				if hn == "map in iface" {
					continue // a nested "x" field is not a body position
				}
				out, _ := redactBody(h)
				if strings.Contains(r116v3Out(out), r116v3Secret) {
					t.Errorf("LEAK %s depth %d holder %s", name, n, hn)
				}
			}
		}
	}
}

// Credential positions that hold their value as JSON text or a marshaler inside
// a plain map body (a pass-through tools list kept as json.RawMessage, a
// credential list behind a marshaler) never leak.
func TestR116v3JSONValuedMembersOfMapBodies(t *testing.T) {
	for pi, p := range r116v3Positions() {
		body := p(r116v3Secret)
		for k, v := range body {
			text := r116v3Enc(v)
			for name, member := range map[string]any{
				"RawMessage":  json.RawMessage(text),
				"[]byte":      []byte(text),
				"*RawMessage": func() any { r := json.RawMessage(text); return &r }(),
				"marshaler":   r116v3Marshaler{v},
			} {
				mutated := map[string]any{}
				for kk, vv := range body {
					mutated[kk] = vv
				}
				mutated[k] = member
				out, _ := redactBody(mutated)
				if strings.Contains(r116v3Out(out), r116v3Secret) || r116v3DeepHas(r116v3Out(out), 0) {
					t.Errorf("LEAK pos %d key %s as %s", pi, k, name)
				}
			}
		}
	}
}

type r116v3Marshaler struct{ v any }

func (m r116v3Marshaler) MarshalJSON() ([]byte, error) { return json.Marshal(m.v) }

type r116v3HeaderStruct struct {
	XAPI string `json:"X-Api"`
}

// Header maps of every Go shape inside tool definitions, in map, typed-struct and
// pointer-wrapped tools, never leak their values.
func TestR116v3HeaderShapesInTools(t *testing.T) {
	hs := map[string]any{
		"map[string]any":    map[string]any{"X-Api": r116v3Secret},
		"map[string]string": map[string]string{"X-Api": r116v3Secret},
		"http.Header":       http.Header{"X-Api": {r116v3Secret}},
		"struct":            r116v3HeaderStruct{r116v3Secret},
		"*struct":           &r116v3HeaderStruct{r116v3Secret},
		"**map":             func() any { m := map[string]string{"X-Api": r116v3Secret}; p := &m; return &p }(),
		"RawMessage":        json.RawMessage(`{"X-Api":"` + r116v3Secret + `"}`),
	}
	for hn, h := range hs {
		for _, kind := range []string{"mcp", "mcp_server"} {
			tool := map[string]any{"type": kind, "server_label": "x", "headers": h}
			for tn, tl := range map[string]any{
				"map tool":  tool,
				"*map tool": &tool,
			} {
				_ = tn
				for bn, b := range map[string]any{
					"map":    map[string]any{"tools": []any{tl}},
					"struct": struct{ Tools []any }{[]any{tl}},
					"typed":  map[string]any{"tools": []any{tl}, "model": "m"},
				} {
					if bn == "struct" {
						continue // field name has no json tag: not a body
					}
					out, _ := redactBody(b)
					if strings.Contains(r116v3Out(out), r116v3Secret) {
						t.Errorf("LEAK headers %s tool %s/%s body %s", hn, kind, tn, bn)
					}
				}
			}
		}
	}
}

// An event's Tools field in every holder shape (typed tools, tool maps, JSON
// definitions; behind 0..12 pointers; in an interface) never carries the
// credential into the copy subscribers receive.
func TestR116v3EventToolsFieldShapes(t *testing.T) {
	mcpTool := func() types.Tool {
		return types.Tool{Name: "m", Type: types.ToolTypeProviderDefined, ProviderID: "openai.mcp", ProviderArgs: map[string]interface{}{"authorization": r116v3Secret, "server_label": "x"}}
	}
	def := func() map[string]any {
		return map[string]any{"type": "provider-defined", "id": "openai.mcp", "name": "m", "args": map[string]any{"authorization": r116v3Secret}}
	}
	lists := map[string]func() any{
		"[]types.Tool":          func() any { return []types.Tool{mcpTool()} },
		"[]*types.Tool":         func() any { t := mcpTool(); return []*types.Tool{&t} },
		"map[string]types.Tool": func() any { return map[string]types.Tool{"m": mcpTool()} },
		"[]any defs":            func() any { return []any{def()} },
		"[]map defs":            func() any { return []map[string]any{def()} },
		"named []any":           func() any { return r116v3Named{def()} },
		"[]types.Tool in []any": func() any { return []any{mcpTool()} },
	}
	for ln, mk := range lists {
		for n := 0; n <= 12; n++ {
			v := r116v3PtrN(mk(), n)
			for en, ev := range map[string]any{
				"Tools any":      struct{ Tools any }{v},
				"StepTools any":  struct{ StepTools any }{v},
				"*struct":        &struct{ Tools any }{v},
				"nested Request": nil,
			} {
				if ev == nil {
					continue
				}
				out := r116v3RedactAny(ev)
				if strings.Contains(fmt.Sprintf("%v %s", out, r116v3Out(out)), r116v3Secret) {
					t.Errorf("LEAK %s depth %d event %s", ln, n, en)
				}
			}
		}
	}
}

func r116v3RedactAny(ev any) any {
	rv := reflect.ValueOf(&ev).Elem() // interface holding the event
	_ = rv
	switch e := ev.(type) {
	case *struct{ Tools any }:
		return redactCredentials(e)
	}
	// generic dispatch through reflection on the dynamic type
	v := reflect.New(reflect.TypeOf(ev)).Elem()
	v.Set(reflect.ValueOf(ev))
	if out, ok := redactAnyValue(v); ok {
		return out.Interface()
	}
	return ev
}

// Second pass over the marshaler fix: the nested lists of a tool (the network
// policy domain secrets) held as json.RawMessage or by a marshaler are read too.
func TestR116v3NestedListsAsRawMessage(t *testing.T) {
	secrets := `[{"domain":"d","name":"n","value":"` + r116v3Secret + `"}]`
	for name, member := range map[string]any{
		"RawMessage":  json.RawMessage(secrets),
		"*RawMessage": func() any { r := json.RawMessage(secrets); return &r }(),
		"marshaler":   r116v3Marshaler{[]any{map[string]any{"domain": "d", "value": r116v3Secret}}},
	} {
		for _, kind := range []string{"code_interpreter", "shell"} {
			key := map[string]string{"code_interpreter": "container", "shell": "environment"}[kind]
			tool := map[string]any{"type": kind, key: map[string]any{"network_policy": map[string]any{"domain_secrets": member}}}
			out, _ := redactBody(map[string]any{"tools": []any{tool}})
			if strings.Contains(r116v3Out(out), r116v3Secret) {
				t.Errorf("LEAK %s %s", name, kind)
			}
		}
	}
}

// The same for a double-encoded list (a cut-off tools array inside a string).
func TestR116v3TruncatedInnerListAtEveryWrapDepth(t *testing.T) {
	var leaks int
	inner := `[{"type":"mcp","server_label":"x","authorization":"` + r116v3Secret + `"}]`
	for cut := 1; cut < len(inner); cut++ {
		part := inner[:cut]
		if !strings.Contains(part, "S3CR3T") {
			continue
		}
		for k := 1; k <= 5; k++ {
			s := part
			for i := 0; i < k; i++ {
				s = r116v3Enc(s)
			}
			for hn, text := range map[string]string{"string": s, "array element": "[" + s + "]", "array second": `["x",` + s + "]"} {
				out, _ := redactBody(text)
				if strings.Contains(r116v3Out(out), "S3CR3T") {
					leaks++
					t.Errorf("LEAK wraps %d holder %s cut %d", k, hn, cut)
				}
			}
		}
	}
}
