package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
)

// refJSONValues is redactJSONValues without the pre-filter.
func r116vrnRefJSONValues(text []byte, layer int) (out []byte, changed, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(text))
	var res []byte
	last := 0
	for {
		var raw json.RawMessage
		valueStart := int(dec.InputOffset())
		err := dec.Decode(&raw)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, false
		}
		valueEnd := int(dec.InputOffset())
		for valueStart < valueEnd && isJSONSpace(text[valueStart]) {
			valueStart++
		}
		tree, ok := decodeTree(raw)
		if !ok {
			return nil, false, false
		}
		tree, ch := r116vrnRefBodyNode(tree, layer, 0)
		if !ch {
			continue
		}
		var buf bytes.Buffer
		encodeTree(&buf, tree)
		res = append(append(res, text[last:valueStart]...), buf.Bytes()...)
		last, changed = valueEnd, true
	}
	if !changed {
		return nil, false, true
	}
	return append(res, text[last:]...), true, true
}

// bodyNode but strings recurse through the unfiltered reference
func r116vrnRefBodyNode(v any, layer, depth int) (any, bool) {
	switch x := v.(type) {
	case *obj:
		_, changed := redactRoot(x, scopeBody)
		return x, changed
	case []any:
		changed := false
		for i, e := range x {
			ne, ch := r116vrnRefBodyNode(e, layer, depth+1)
			x[i], changed = ne, changed || ch
		}
		return x, changed
	case string:
		out, changed := r116vrnRefString(x, layer+1)
		return out, changed
	}
	return v, false
}

func r116vrnRefString(s string, layer int) (string, bool) {
	if layer > maxStringUnwrap {
		return s, false
	}
	t := strings.TrimSpace(s)
	if t != "" && (t[0] == '{' || t[0] == '[' || t[0] == '"') {
		if out, ch, ok := r116vrnRefJSONValues([]byte(s), layer); ok && ch {
			return string(out), true
		}
	}
	return redactString(s, layer) // base64 and SSE parts stay the real code
}

// Property F: a value whose encoded form the filter calls clean is unchanged
// by the unfiltered pipeline.
func TestR116verifyredactnormalPrefilterSound(t *testing.T) {
	rng := rand.New(rand.NewSource(116))
	keys := []string{"tools", `tools`, `tools`, `to\/ols`, "Tools", "TOOLS", "tool", "requests", "providerOptions", "provider_options", "gateway", "byok", "authorization", "type", "mcp", "data", "a<b", "x&y", " k", "é", "😀", "tools ", " tools"}
	var gen func(d int) string
	gen = func(d int) string {
		switch n := rng.Intn(12); {
		case d > 4 || n < 3:
			c := []string{`"s"`, `1`, `null`, `true`, `"<&>"`, `"mcp"`, `" "`, `"tools"`, `"😀"`, `"data: {\"tools\":[{\"type\":\"mcp\",\"authorization\":\"X\"}]}"`}
			return c[rng.Intn(len(c))]
		case n < 7:
			var parts []string
			for i := rng.Intn(4); i >= 0; i-- {
				k := keys[rng.Intn(len(keys))]
				v := gen(d + 1)
				if k == "type" && rng.Intn(2) == 0 {
					v = `"mcp"`
				}
				if k == "tools" || k == `tools` {
					v = "[" + `{"type":"mcp","authorization":"SECRET"}` + "]"
				}
				parts = append(parts, `"`+k+`":`+v)
			}
			return "{" + strings.Join(parts, ",") + "}"
		case n < 10:
			var parts []string
			for i := rng.Intn(3); i >= 0; i-- {
				parts = append(parts, gen(d+1))
			}
			return "[" + strings.Join(parts, ",") + "]"
		default:
			b, _ := json.Marshal(gen(d + 1))
			return string(b)
		}
	}
	checked, cleanN := 0, 0
	for i := 0; i < 2500; i++ {
		txt := gen(0)
		if !json.Valid([]byte(txt)) {
			continue
		}
		for _, v := range []interface{}{json.RawMessage(txt), []byte(txt), txt, []interface{}{json.RawMessage(txt)}, map[string]interface{}{"k": json.RawMessage(txt)}} {
			enc, ok := jsonView(v)
			if !ok {
				continue
			}
			checked++
			if mayRedact(enc, true, bodyWords...) {
				continue
			}
			cleanN++
			// reference pipeline without the filter, on the same view
			tree, ok := decodeTree(enc)
			if !ok {
				t.Fatalf("view not decodable: %s", enc)
			}
			var ch bool
			switch x := tree.(type) {
			case string:
				_, ch = r116vrnRefString(x, 0)
			case []any:
				_, ch = r116vrnRefBodyNode(tree, 0, 0)
			default:
				_, ch = redactRoot(tree, scopeBody)
			}
			if ch {
				t.Fatalf("filter says clean but the pipeline changes it\n value %T %.300s\n enc %.300s", v, fmt.Sprint(v), enc)
			}
		}
		// text level
		for _, tl := range r116vrnTextLayers() {
			s := tl.f(txt)
			start, _ := trimJSONSpace([]byte(s))
			if start >= len(s) {
				continue
			}
			if out, ch, ok := r116vrnRefJSONValues([]byte(strings.TrimSpace(strings.TrimPrefix(s, "\xef\xbb\xbf"))), 0); ok && ch {
				if _, rch := redactText([]byte(s), 0); !rch {
					_ = out
					t.Fatalf("redactText misses a change the unfiltered JSON pipeline makes: layer %s\n %.300q", tl.name, s)
				}
			}
		}
	}
	t.Logf("%d values, %d filtered clean", checked, cleanN)
}
