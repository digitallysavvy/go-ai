package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Proof A(b) and A(c): a generated leak test. For every body template the
// generator places a unique marker at EVERY position of the template (every
// value, as itself, wrapped in an object and in a list, and as every object
// key) and runs the result through every encoding / body kind. The oracle is
// the contract's path table (r115redactRule): a marker at a redacted position
// must be absent from the output (leak test), a marker anywhere else must be
// present (over-redaction test).

type r115redactRule struct {
	pattern string // dot path, "*" matches one segment
	leaves  bool   // only scalar leaves at or under the match are redacted (keys kept); else the whole subtree
}

type r115redactTemplate struct {
	name  string
	tree  map[string]interface{}
	rules []r115redactRule
}

type r115redactObj = map[string]interface{}
type r115redactList = []interface{}

func r115redactTemplates() []r115redactTemplate {
	secret := func(domain string) r115redactList {
		return r115redactList{r115redactObj{"domain": domain, "name": "K", "value": "v"}, r115redactObj{"domain": "b.example", "name": "K2", "value": "v2"}}
	}
	policy := func(key string) r115redactObj {
		return r115redactObj{"type": "allowlist", "allowed_domains": r115redactList{"a.example"}, key: secret("a.example")}
	}
	camelPolicy := func() r115redactObj {
		return r115redactObj{"type": "allowlist", "domainSecrets": secret("a.example")}
	}
	return []r115redactTemplate{
		{"openai responses wire", r115redactObj{
			"model": "gpt-5", "input": "hi", "stream": false,
			"tools": r115redactList{
				r115redactObj{"type": "mcp", "server_label": "docs", "server_url": "https://m.example", "authorization": "v", "headers": r115redactObj{"X-Key": "v", "X-Other": "w"}},
				r115redactObj{"type": "code_interpreter", "container": r115redactObj{"type": "auto", "network_policy": r115redactObj{"type": "allowlist", "domain_secrets": secret("a.example")}}},
				r115redactObj{"type": "shell", "environment": r115redactObj{"type": "container_auto", "network_policy": policy("domain_secrets")}},
				r115redactObj{"type": "function", "name": "f", "parameters": r115redactObj{"type": "object", "properties": r115redactObj{"authorization": r115redactObj{"type": "string"}}}},
			}},
			[]r115redactRule{
				{"tools.#0.authorization", false}, {"tools.#0.headers.*", false},
				{"tools.#1.container.network_policy.domain_secrets.#*.value", false},
				{"tools.#2.environment.network_policy.domain_secrets.#*.value", false},
			}},
		{"google interactions", r115redactObj{
			"model": "gemini-3", "input": "hi",
			"tools": r115redactList{
				r115redactObj{"type": "mcp_server", "name": "s", "url": "https://m.example", "headers": r115redactObj{"Authorization": "v", "X": "w"}},
				r115redactObj{"type": "google_search"},
			}},
			[]r115redactRule{{"tools.#0.headers.*", false}}},
		{"gateway byok", r115redactObj{
			"prompt": r115redactList{r115redactObj{"role": "user", "content": "hi"}},
			"providerOptions": r115redactObj{
				"gateway": r115redactObj{
					"byok":  r115redactObj{"anthropic": r115redactList{r115redactObj{"apiKey": "v", "region": "r"}}, "openai": r115redactList{r115redactObj{"apiKey": "v"}}, "empty": r115redactObj{}},
					"order": r115redactList{"anthropic"},
				},
				"anthropic": r115redactObj{"thinking": r115redactObj{"type": "enabled"}},
			}},
			[]r115redactRule{{"providerOptions.gateway.byok", true}}},
		{"gateway batch byok", r115redactObj{
			"requests": r115redactList{
				r115redactObj{"custom_id": "1", "options": r115redactObj{"prompt": r115redactList{}, "providerOptions": r115redactObj{"gateway": r115redactObj{"byok": r115redactObj{"openai": r115redactList{r115redactObj{"apiKey": "v"}}}}}}},
				r115redactObj{"custom_id": "2", "options": r115redactObj{"prompt": r115redactList{}}},
			},
			"providerOptions": r115redactObj{"gateway": r115redactObj{"byok": r115redactObj{"anthropic": r115redactObj{"apiKey": "v"}}}}},
			[]r115redactRule{{"requests.#*.options.providerOptions.gateway.byok", true}, {"providerOptions.gateway.byok", true}}},
		{"gateway forwarded provider tools", r115redactObj{
			"tools": r115redactList{
				r115redactObj{"type": "provider", "name": "docs", "id": "openai.mcp", "args": r115redactObj{"serverLabel": "docs", "authorization": "v", "headers": r115redactObj{"X": "v"}}},
				r115redactObj{"type": "provider", "name": "ci", "id": "openai.code_interpreter", "args": r115redactObj{"container": r115redactObj{"networkPolicy": camelPolicy()}}},
				r115redactObj{"type": "provider", "name": "sh", "id": "openai.shell", "args": r115redactObj{"environment": r115redactObj{"networkPolicy": camelPolicy()}}},
				r115redactObj{"type": "provider", "name": "g", "id": "google.mcp_server", "args": r115redactObj{"url": "https://m.example", "headers": r115redactObj{"Authorization": "v"}}},
				r115redactObj{"type": "function", "name": "f"},
			}},
			[]r115redactRule{
				{"tools.#0.args.authorization", false}, {"tools.#0.args.headers.*", false},
				{"tools.#1.args.container.networkPolicy.domainSecrets.#*.value", false},
				{"tools.#2.args.environment.networkPolicy.domainSecrets.#*.value", false},
				{"tools.#3.args.headers.*", false},
			}},
	}
}

func (r r115redactRule) matchPrefix(path []string) (matched, strictlyDeeper bool) {
	segs := strings.Split(r.pattern, ".")
	if len(path) < len(segs) {
		return false, false
	}
	for i, s := range segs {
		switch {
		case s == "*":
			if strings.HasPrefix(path[i], "#") {
				return false, false
			}
		case s == "#*":
			if !strings.HasPrefix(path[i], "#") {
				return false, false
			}
		case s != path[i]:
			return false, false
		}
	}
	return true, len(path) > len(segs)
}

// r115redactExpectGone is the contract oracle: is a marker at this position
// (a value, or an object key whose object is at path) redacted?
func r115redactExpectGone(rules []r115redactRule, path []string, isKey bool, scalarLeaf bool) bool {
	for _, r := range rules {
		if isKey {
			// A key at object path: its object is the parent. Keys of the
			// redacted object itself vanish in "whole" mode; in "leaves"
			// mode (and for per-name rules such as headers.*) keys stay.
			if !r.leaves {
				if ok, _ := r.matchPrefix(path[:len(path)-1]); ok {
					return true
				}
			}
			continue
		}
		ok, _ := r.matchPrefix(path)
		if !ok {
			continue
		}
		if !r.leaves || scalarLeaf {
			return true
		}
	}
	return false
}

type r115redactPos struct {
	path   []string
	isKey  bool
	mutate func() interface{} // tree with the marker placed
	gone   bool
	desc   string
}

func r115redactClone(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = r115redactClone(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = r115redactClone(e)
		}
		return out
	}
	return v
}

func r115redactGet(root interface{}, path []string) interface{} {
	cur := root
	for _, s := range path {
		switch x := cur.(type) {
		case map[string]interface{}:
			cur = x[s]
		case []interface{}:
			i, _ := strconv.Atoi(strings.TrimPrefix(s, "#"))
			cur = x[i]
		}
	}
	return cur
}

// r115redactPlace returns a clone of root with the node at path replaced.
func r115redactPlace(root map[string]interface{}, path []string, v interface{}) map[string]interface{} {
	c := r115redactClone(root).(map[string]interface{})
	var cur interface{} = c
	for _, s := range path[:len(path)-1] {
		switch x := cur.(type) {
		case map[string]interface{}:
			cur = x[s]
		case []interface{}:
			i, _ := strconv.Atoi(strings.TrimPrefix(s, "#"))
			cur = x[i]
		}
	}
	last := path[len(path)-1]
	switch x := cur.(type) {
	case map[string]interface{}:
		x[last] = v
	case []interface{}:
		i, _ := strconv.Atoi(strings.TrimPrefix(last, "#"))
		x[i] = v
	}
	return c
}

func r115redactRenameKey(root map[string]interface{}, path []string, newKey string) map[string]interface{} {
	c := r115redactClone(root).(map[string]interface{})
	parent := c
	if len(path) > 1 {
		parent = r115redactGet(c, path[:len(path)-1]).(map[string]interface{})
	}
	last := path[len(path)-1]
	parent[newKey] = parent[last]
	delete(parent, last)
	return c
}

func r115redactIsScalar(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return false
	}
	return true
}

// r115redactPositions enumerates every marker placement of a template.
func r115redactPositions(tpl r115redactTemplate) []r115redactPos {
	var out []r115redactPos
	var walk func(path []string, node interface{})
	walk = func(path []string, node interface{}) {
		if len(path) > 0 {
			p := append([]string(nil), path...)
			scalar := r115redactIsScalar(node)
			add := func(desc string, newValue interface{}, valuePath []string, valueScalar bool) {
				out = append(out, r115redactPos{
					path: valuePath, desc: p2s(p) + " " + desc,
					gone:   r115redactExpectGone(tpl.rules, valuePath, false, valueScalar),
					mutate: func() interface{} { return r115redactPlace(tpl.tree, p, newValue) },
				})
			}
			add("value", r115redactMarker, p, true)
			add("in object", r115redactObj{"x": r115redactMarker}, append(append([]string(nil), p...), "x"), true)
			add("in list", r115redactList{r115redactMarker}, append(append([]string(nil), p...), "#0"), true)
			_ = scalar
			if _, isObjKey := r115redactGet(tpl.tree, p[:len(p)-1]).(map[string]interface{}); isObjKey || len(p) == 1 {
				out = append(out, r115redactPos{
					path: p, isKey: true, desc: p2s(p) + " key",
					gone:   r115redactExpectGone(tpl.rules, p, true, false),
					mutate: func() interface{} { return r115redactRenameKey(tpl.tree, p, r115redactMarker) },
				})
			}
		}
		switch x := node.(type) {
		case map[string]interface{}:
			for k, v := range x {
				walk(append(path, k), v)
			}
		case []interface{}:
			for i, v := range x {
				walk(append(path, "#"+strconv.Itoa(i)), v)
			}
		}
	}
	walk(nil, tpl.tree)
	return out
}

func p2s(p []string) string { return strings.Join(p, ".") }

var r115redactUnicodeEsc = regexp.MustCompile(`\\u([0-9a-fA-F]{4})`)

// r115redactNormalize decodes \uXXXX escapes and drops backslashes, so a
// marker spelled in any escaped (or double-escaped) form is found.
func r115redactNormalize(s string) string {
	for i := 0; i < 3; i++ {
		s = r115redactUnicodeEsc.ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.ParseUint(m[2:], 16, 32)
			return string(rune(n))
		})
	}
	return strings.ReplaceAll(s, `\`, "")
}

func r115redactEscapeAll(text string) string {
	var b strings.Builder
	inStr, esc := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inStr {
			switch {
			case esc:
				esc = false
				b.WriteByte(c)
			case c == '\\':
				esc = true
				b.WriteByte(c)
			case c == '"':
				inStr = false
				b.WriteByte(c)
			case c < 0x80 && c >= 0x20:
				fmt.Fprintf(&b, `\u%04x`, c)
			default:
				b.WriteByte(c)
			}
			continue
		}
		if c == '"' {
			inStr = true
		}
		b.WriteByte(c)
	}
	return b.String()
}

type r115redactEncoding struct {
	name string
	// build gives the body and the first-segment key whose value the
	// encoding drops (duplicate-key last-wins), if any.
	build func(variant, clean map[string]interface{}) (body interface{}, droppedRoot string)
}

func r115redactJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func r115redactEncodings() []r115redactEncoding {
	indent := func(v interface{}) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) }
	dupRoot := func(variant, clean map[string]interface{}, first bool) (string, string) {
		// the first root key of the clean body gets a second occurrence
		var key string
		for k := range variant {
			if key == "" || k < key {
				key = k
			}
		}
		v, _ := json.Marshal(variant[key])
		c, _ := json.Marshal(clean[key])
		k, _ := json.Marshal(key)
		rest := r115redactJSON(variant)
		inner := strings.TrimSuffix(strings.TrimPrefix(rest, "{"), "}")
		if first {
			return "{" + string(k) + ":" + string(v) + "," + inner + "," + string(k) + ":" + string(c) + "}", key
		}
		return "{" + string(k) + ":" + string(c) + "," + inner + "," + string(k) + ":" + string(v) + "}", ""
	}
	sse := func(payload string, term string) string {
		return "event: x" + term + "data: " + payload + term + term + "data: [DONE]" + term + term
	}
	return []r115redactEncoding{
		{"typed map", func(v, c map[string]interface{}) (interface{}, string) { return v, "" }},
		{"typed list", func(v, c map[string]interface{}) (interface{}, string) { return []interface{}{c, v}, "" }},
		{"string", func(v, c map[string]interface{}) (interface{}, string) { return r115redactJSON(v), "" }},
		{"bytes", func(v, c map[string]interface{}) (interface{}, string) { return []byte(r115redactJSON(v)), "" }},
		{"raw message", func(v, c map[string]interface{}) (interface{}, string) {
			return json.RawMessage(r115redactJSON(v)), ""
		}},
		{"pretty", func(v, c map[string]interface{}) (interface{}, string) { return indent(v), "" }},
		{"bom and whitespace", func(v, c map[string]interface{}) (interface{}, string) {
			return "\xef\xbb\xbf \r\n\t" + r115redactJSON(v) + " \n", ""
		}},
		{"escaped spelling", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactEscapeAll(r115redactJSON(v)), ""
		}},
		{"duplicate root key, credential first", func(v, c map[string]interface{}) (interface{}, string) {
			s, k := dupRoot(v, c, true)
			return s, k
		}},
		{"duplicate root key, credential last", func(v, c map[string]interface{}) (interface{}, string) {
			s, k := dupRoot(v, c, false)
			return s, k
		}},
		{"json lines", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactJSON(c) + "\n" + r115redactJSON(v) + "\n" + r115redactJSON(c) + "\n", ""
		}},
		{"json lines crlf", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactJSON(v) + "\r\n" + r115redactJSON(c) + "\r\n", ""
		}},
		{"concatenated values", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactJSON(c) + r115redactJSON(v), ""
		}},
		{"array of bodies", func(v, c map[string]interface{}) (interface{}, string) {
			return "[" + r115redactJSON(c) + "," + r115redactJSON(v) + "]", ""
		}},
		{"nested arrays", func(v, c map[string]interface{}) (interface{}, string) {
			return "[[" + r115redactJSON(v) + "]]", ""
		}},
		{"sse", func(v, c map[string]interface{}) (interface{}, string) { return sse(r115redactJSON(v), "\n"), "" }},
		{"sse crlf", func(v, c map[string]interface{}) (interface{}, string) { return sse(r115redactJSON(v), "\r\n"), "" }},
		{"sse cr", func(v, c map[string]interface{}) (interface{}, string) { return sse(r115redactJSON(v), "\r"), "" }},
		{"sse multi data lines", func(v, c map[string]interface{}) (interface{}, string) {
			lines := strings.Split(indent(v), "\n")
			return "event: x\ndata: " + strings.Join(lines, "\ndata: ") + "\n\n", ""
		}},
		{"sse escaped", func(v, c map[string]interface{}) (interface{}, string) {
			return sse(r115redactEscapeAll(r115redactJSON(v)), "\n"), ""
		}},
		{"double encoded", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactJSON(r115redactJSON(v)), ""
		}},
		{"triple encoded", func(v, c map[string]interface{}) (interface{}, string) {
			return r115redactJSON(r115redactJSON(r115redactJSON(v))), ""
		}},
		{"invalid utf-8 elsewhere", func(v, c map[string]interface{}) (interface{}, string) {
			return strings.Replace(r115redactJSON(v), `"model":`, "\"bad\xff\":1,\"model\":", 1), ""
		}},
	}
}

func r115redactText(out interface{}) string {
	switch v := out.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case json.RawMessage:
		return string(v)
	}
	return r115redactJSON(out)
}

func r115redactRun(t *testing.T, expectGone bool) {
	t.Helper()
	cases, failures := 0, 0
	for _, tpl := range r115redactTemplates() {
		clean := r115redactClone(tpl.tree).(map[string]interface{})
		positions := r115redactPositions(tpl)
		if len(positions) < 20 {
			t.Fatalf("%s: only %d positions", tpl.name, len(positions))
		}
		for _, enc := range r115redactEncodings() {
			for _, pos := range positions {
				variant := pos.mutate().(map[string]interface{})
				body, dropped := enc.build(variant, clean)
				gone := pos.gone || (dropped != "" && len(pos.path) > 0 && pos.path[0] == dropped)
				if gone != expectGone {
					continue
				}
				cases++
				out, _ := redactBody(body)
				text := r115redactNormalize(r115redactText(out))
				has := strings.Contains(text, r115redactMarker)
				if (gone && has) || (!gone && !has) {
					if failures++; failures > 15 {
						t.Fatalf("too many failures")
					}
				}
				if gone && has {
					t.Errorf("LEAK %s / %s / %s: marker in output: %.160s", tpl.name, enc.name, pos.desc, r115redactText(out))
				}
				if !gone && !has {
					t.Errorf("OVER-REDACTION %s / %s / %s: marker missing: %.160s", tpl.name, enc.name, pos.desc, r115redactText(out))
				}
			}
		}
	}
	if cases < 2000 {
		t.Fatalf("only %d generated cases", cases)
	}
	t.Logf("%d generated cases (expectGone=%v)", cases, expectGone)
}

func TestR115redactGeneratedLeak(t *testing.T)            { r115redactRun(t, true) }
func TestR115redactGeneratedNoOverRedaction(t *testing.T) { r115redactRun(t, false) }

var _ = bytes.Equal
