package telemetry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, slice redact-normal. Executable spec of the redaction contract:
// one reference redactor over the generic JSON tree (rnRef, written straight
// from the contract and sharing no code with the production table), a
// generator of trees with credentials planted at rule and at non-rule
// positions, and an alphabet of Go spellings of the same tree. The properties
// hold for every (tree, spelling) pair, so a new spelling cannot be a new bug.

const rnMarker = "[redacted]"

// ---------------------------------------------------------------- reference

func rnRef(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := rnCloneMap(x)
		if tools, ok := out["tools"].([]any); ok {
			nt := make([]any, len(tools))
			for i, it := range tools {
				nt[i] = rnRefTool(it)
			}
			out["tools"] = nt
		}
		if po, ok := out["providerOptions"]; ok {
			out["providerOptions"] = rnRefPO(po)
		}
		if reqs, ok := out["requests"].([]any); ok {
			nr := make([]any, len(reqs))
			for i, r := range reqs {
				nr[i] = r
				rm, ok := r.(map[string]any)
				if !ok {
					continue
				}
				om, ok := rm["options"].(map[string]any)
				if !ok {
					continue
				}
				if po, ok := om["providerOptions"]; ok {
					om2, rm2 := rnCloneMap(om), rnCloneMap(rm)
					om2["providerOptions"] = rnRefPO(po)
					rm2["options"] = om2
					nr[i] = rm2
				}
			}
			out["requests"] = nr
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = rnRef(e)
		}
		return out
	}
	return v
}

func rnCloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func rnRefPO(po any) any {
	pm, ok := po.(map[string]any)
	if !ok {
		return po
	}
	gm, ok := pm["gateway"].(map[string]any)
	if !ok {
		return po
	}
	b, present := gm["byok"]
	if !present {
		return po
	}
	g2, p2 := rnCloneMap(gm), rnCloneMap(pm)
	g2["byok"] = rnLeaves(b)
	p2["gateway"] = g2
	return p2
}

func rnLeaves(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = rnLeaves(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = rnLeaves(e)
		}
		return out
	}
	return rnMarker
}

func rnRefTool(it any) any {
	m, ok := it.(map[string]any)
	if !ok {
		return it
	}
	m = rnCloneMap(m)
	switch m["type"] {
	case "mcp":
		rnRefMCP(m)
	case "mcp_server":
		rnRefHeaders(m)
	case "code_interpreter":
		rnRefContainer(m, "container")
	case "shell":
		rnRefContainer(m, "environment")
	}
	if id, _ := m["id"].(string); id != "" {
		if a, ok := m["args"].(map[string]any); ok {
			a = rnCloneMap(a)
			switch id {
			case "openai.mcp":
				rnRefMCP(a)
			case "google.mcp_server":
				rnRefHeaders(a)
			case "openai.code_interpreter":
				rnRefContainer(a, "container")
			case "openai.shell":
				rnRefContainer(a, "environment")
			}
			m["args"] = a
		}
	}
	return m
}

func rnRefMCP(m map[string]any) {
	if v, ok := m["authorization"]; ok && v != nil {
		m["authorization"] = rnMarker
	}
	rnRefHeaders(m)
}

func rnRefHeaders(m map[string]any) {
	if h, ok := m["headers"].(map[string]any); ok {
		n := map[string]any{}
		for k := range h {
			n[k] = rnMarker
		}
		m["headers"] = n
	}
}

func rnRefContainer(m map[string]any, key string) {
	c, ok := m[key].(map[string]any)
	if !ok {
		return
	}
	c = rnCloneMap(c)
	for _, pk := range []string{"network_policy", "networkPolicy"} {
		p, ok := c[pk].(map[string]any)
		if !ok {
			continue
		}
		p = rnCloneMap(p)
		for _, sk := range []string{"domain_secrets", "domainSecrets"} {
			l, ok := p[sk].([]any)
			if !ok {
				continue
			}
			nl := make([]any, len(l))
			for i, s := range l {
				nl[i] = s
				if sm, ok := s.(map[string]any); ok {
					if _, has := sm["value"]; has {
						sm = rnCloneMap(sm)
						sm["value"] = rnMarker
						nl[i] = sm
					}
				}
			}
			p[sk] = nl
		}
		c[pk] = p
	}
	m[key] = c
}

// ---------------------------------------------------------------- generator

type rnTree struct {
	root    any      // map or list of maps
	secrets []string // planted at rule positions: must not survive
	plain   []string // planted at non-rule positions: must survive
}

type rnPlant func(r *rand.Rand, m map[string]any, nextSecret func() string)

func rnPlants() []rnPlant {
	toolsAppend := func(m map[string]any, t any) {
		l, _ := m["tools"].([]any)
		m["tools"] = append(l, t)
	}
	return []rnPlant{
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"type": "mcp", "server_label": "l", "authorization": s(), "headers": map[string]any{"X-A": s()}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"type": "code_interpreter", "container": map[string]any{"type": "auto", "network_policy": map[string]any{"domain_secrets": []any{map[string]any{"domain": "d", "value": s()}}}}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"type": "shell", "environment": map[string]any{"network_policy": map[string]any{"domain_secrets": []any{map[string]any{"domain": "d", "value": s()}, map[string]any{"domain": "e", "value": s()}}}}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"type": "provider-defined", "id": "openai.mcp", "name": "m", "args": map[string]any{"authorization": s(), "headers": map[string]any{"H": s()}}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"id": "google.mcp_server", "args": map[string]any{"headers": map[string]any{"H": s()}}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			toolsAppend(m, map[string]any{"id": "openai.code_interpreter", "args": map[string]any{"container": map[string]any{"networkPolicy": map[string]any{"domainSecrets": []any{map[string]any{"value": s()}}}}}})
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			m["providerOptions"] = map[string]any{"gateway": map[string]any{"byok": map[string]any{"openai": map[string]any{"apiKey": s()}, "list": []any{s(), map[string]any{"k": s()}}}}}
		},
		func(r *rand.Rand, m map[string]any, s func() string) {
			m["requests"] = []any{map[string]any{"options": map[string]any{"providerOptions": map[string]any{"gateway": map[string]any{"byok": map[string]any{"a": []any{s()}}}}}}}
		},
	}
}

func rnGenBody(r *rand.Rand, seq *int, wantPlants int) (map[string]any, []string, []string) {
	var secrets, plain []string
	next := func() string { *seq++; s := fmt.Sprintf("SECRETVAL%05d", *seq); secrets = append(secrets, s); return s }
	nonrule := func() string { *seq++; s := fmt.Sprintf("PLAINVAL%05d", *seq); plain = append(plain, s); return s }
	m := map[string]any{"model": "m", "temperature": json.Number("0.5")}
	m["messages"] = []any{map[string]any{"role": "user", "content": nonrule()}, map[string]any{"role": "tool", "headers": map[string]any{"authorization": nonrule()}}}
	if r.Intn(2) == 0 {
		m["authorization"] = nonrule()
	}
	if r.Intn(2) == 0 {
		// a function tool and an unrelated provider option: no rule applies
		l, _ := m["tools"].([]any)
		m["tools"] = append(l, map[string]any{"type": "function", "name": "f", "parameters": map[string]any{"x": nonrule()}})
	}
	plants := rnPlants()
	for _, i := range r.Perm(len(plants))[:wantPlants] {
		plants[i](r, m, next)
	}
	if _, ok := m["providerOptions"]; !ok && r.Intn(2) == 0 {
		m["providerOptions"] = map[string]any{"openai": map[string]any{"apiKey": nonrule()}}
	}
	return m, secrets, plain
}

func rnGen(r *rand.Rand, seq *int, list bool) rnTree {
	n := 1
	if list {
		n = 2 + r.Intn(2)
	}
	var elems []any
	var t rnTree
	for i := 0; i < n; i++ {
		m, s, p := rnGenBody(r, seq, 1+r.Intn(3))
		elems = append(elems, m)
		t.secrets, t.plain = append(t.secrets, s...), append(t.plain, p...)
	}
	if list {
		t.root = elems
	} else {
		t.root = elems[0]
	}
	return t
}

// ---------------------------------------------------------------- spellings

type rnMarshalerV struct{ v any }

func (m rnMarshalerV) MarshalJSON() ([]byte, error) { return json.Marshal(m.v) }

type rnMarshalerP struct{ v any }

func (m *rnMarshalerP) MarshalJSON() ([]byte, error) { return json.Marshal(m.v) }

type rnStringer struct{ s string }

func (s rnStringer) String() string { return s.s }

type rnNamedStr string
type rnNamedBytes []byte

type rnToolT struct {
	Type          string            `json:"type,omitempty"`
	ID            string            `json:"id,omitempty"`
	Name          string            `json:"name,omitempty"`
	Label         string            `json:"server_label,omitempty"`
	Authorization *string           `json:"authorization,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Args          any               `json:"args,omitempty"`
	Container     any               `json:"container,omitempty"`
	Environment   any               `json:"environment,omitempty"`
	Parameters    any               `json:"parameters,omitempty"`
}

type rnBodyT struct {
	Model           string            `json:"model,omitempty"`
	Temperature     json.Number       `json:"temperature,omitempty"`
	Messages        []any             `json:"messages,omitempty"`
	Authorization   string            `json:"authorization,omitempty"`
	Tools           []rnToolT         `json:"tools,omitempty"`
	ProviderOptions map[string]any    `json:"providerOptions,omitempty"`
	Requests        []json.RawMessage `json:"requests,omitempty"`
}

func rnEnc(v any) []byte { b, _ := json.Marshal(v); return b }

func rnPtrN(v any, n int) any {
	for i := 0; i < n; i++ {
		pp := reflect.New(reflect.TypeOf(v))
		pp.Elem().Set(reflect.ValueOf(v))
		v = pp.Interface()
	}
	return v
}

// rnPtrIface: pointer to an interface holding a pointer to the value.
func rnPtrIface(v any) any {
	var a any = &v
	return &a
}

type rnSpelling struct {
	name string
	make func(t rnTree) (any, bool) // value, ok (the spelling applies)
	// wantUnchanged: Stringer-only types are not JSON
}

func rnTyped(root any) (any, bool) {
	enc := rnEnc(root)
	switch x := root.(type) {
	case map[string]any:
		var b rnBodyT
		if json.Unmarshal(enc, &b) != nil || !bytes.Equal(canonJSON(rnEnc(b)), canonJSON(enc)) {
			return nil, false
		}
		return b, true
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			v, ok := rnTyped(e)
			if !ok {
				return nil, false
			}
			out[i] = v
		}
		return out, true
	}
	return nil, false
}

func canonJSON(b []byte) []byte {
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return b
	}
	return rnEnc(v)
}

func rnSpellings() []rnSpelling {
	var out []rnSpelling
	add := func(name string, f func(t rnTree) (any, bool)) { out = append(out, rnSpelling{name, f}) }
	add("generic", func(t rnTree) (any, bool) { return t.root, true })
	add("typed", func(t rnTree) (any, bool) { return rnTyped(t.root) })
	add("typed-ptr", func(t rnTree) (any, bool) {
		v, ok := rnTyped(t.root)
		if !ok {
			return nil, false
		}
		return rnPtrN(v, 1), true
	})
	add("any-list-of-typed", func(t rnTree) (any, bool) {
		if _, isList := t.root.([]any); !isList {
			return nil, false
		}
		return rnTyped(t.root)
	})
	for _, n := range []int{1, 2, 3, 8, 9, 12} {
		n := n
		add(fmt.Sprintf("generic-ptr%d", n), func(t rnTree) (any, bool) { return rnPtrN(t.root, n), true })
		add(fmt.Sprintf("typed-ptr%d", n), func(t rnTree) (any, bool) {
			v, ok := rnTyped(t.root)
			if !ok {
				return nil, false
			}
			return rnPtrN(v, n), true
		})
	}
	add("ptr-iface-ptr", func(t rnTree) (any, bool) { return rnPtrIface(t.root), true })
	add("ptr-iface-ptr-typed", func(t rnTree) (any, bool) {
		v, ok := rnTyped(t.root)
		if !ok {
			return nil, false
		}
		return rnPtrIface(v), true
	})
	add("RawMessage", func(t rnTree) (any, bool) { return json.RawMessage(rnEnc(t.root)), true })
	add("*RawMessage", func(t rnTree) (any, bool) { r := json.RawMessage(rnEnc(t.root)); return &r, true })
	add("[]byte", func(t rnTree) (any, bool) { return rnEnc(t.root), true })
	add("named-bytes", func(t rnTree) (any, bool) { return rnNamedBytes(rnEnc(t.root)), true })
	add("*[]byte", func(t rnTree) (any, bool) { b := rnEnc(t.root); return &b, true })
	add("string", func(t rnTree) (any, bool) { return string(rnEnc(t.root)), true })
	add("named-string", func(t rnTree) (any, bool) { return rnNamedStr(rnEnc(t.root)), true })
	add("marshaler-value", func(t rnTree) (any, bool) { return rnMarshalerV{t.root}, true })
	add("marshaler-ptr", func(t rnTree) (any, bool) { return &rnMarshalerP{t.root}, true })
	add("marshaler-in-map", func(t rnTree) (any, bool) {
		m, ok := t.root.(map[string]any)
		if !ok {
			return nil, false
		}
		out := map[string]any{}
		for k, v := range m {
			out[k] = rnMarshalerV{v}
		}
		return out, true
	})
	add("rawmessage-members", func(t rnTree) (any, bool) {
		m, ok := t.root.(map[string]any)
		if !ok {
			return nil, false
		}
		out := map[string]any{}
		for k, v := range m {
			out[k] = json.RawMessage(rnEnc(v))
		}
		return out, true
	})
	add("list-of-rawmessage", func(t rnTree) (any, bool) {
		l, ok := t.root.([]any)
		if !ok {
			return nil, false
		}
		out := make([]json.RawMessage, len(l))
		for i, e := range l {
			out[i] = rnEnc(e)
		}
		return out, true
	})
	add("list-of-strings", func(t rnTree) (any, bool) {
		l, ok := t.root.([]any)
		if !ok {
			return nil, false
		}
		out := make([]any, len(l))
		for i, e := range l {
			out[i] = string(rnEnc(e))
		}
		return out, true
	})
	add("list-of-bytes", func(t rnTree) (any, bool) {
		l, ok := t.root.([]any)
		if !ok {
			return nil, false
		}
		out := make([][]byte, len(l))
		for i, e := range l {
			out[i] = rnEnc(e)
		}
		return out, true
	})
	add("list-of-ptr-typed", func(t rnTree) (any, bool) {
		l, ok := t.root.([]any)
		if !ok {
			return nil, false
		}
		out := make([]any, len(l))
		for i, e := range l {
			v, ok := rnTyped(e)
			if !ok {
				return nil, false
			}
			out[i] = rnPtrN(v, 1+i)
		}
		return out, true
	})
	for n := 1; n <= 6; n++ {
		n := n
		add(fmt.Sprintf("string-layers%d", n), func(t rnTree) (any, bool) { return rnLayers(rnEnc(t.root), n), true })
		add(fmt.Sprintf("bytes-layers%d", n), func(t rnTree) (any, bool) { return []byte(rnLayers(rnEnc(t.root), n)), true })
		add(fmt.Sprintf("list-string-layers%d", n), func(t rnTree) (any, bool) {
			l, ok := t.root.([]any)
			if !ok {
				return nil, false
			}
			out := make([]any, len(l))
			for i, e := range l {
				out[i] = rnLayers(rnEnc(e), n)
			}
			return out, true
		})
	}
	add("jsonlines", func(t rnTree) (any, bool) { return rnJoin(t.root, "\n", "", ""), true })
	add("concatenated", func(t rnTree) (any, bool) { return rnJoin(t.root, "", "", ""), true })
	add("sse", func(t rnTree) (any, bool) { return rnJoin(t.root, "\n\n", "data: ", "\n\n"), true })
	add("sse-crlf-bytes", func(t rnTree) (any, bool) {
		return []byte(rnJoin(t.root, "\r\n\r\n", "event: x\r\ndata: ", "\r\n\r\n")), true
	})
	add("sse-in-string", func(t rnTree) (any, bool) { return rnLayers([]byte(rnJoin(t.root, "\n\n", "data: ", "\n\n")), 1), true })
	add("bom-space", func(t rnTree) (any, bool) { return "\xef\xbb\xbf  \n" + string(rnEnc(t.root)) + " \n", true })
	return out
}

// rnLayers is the text wrapped n times in a JSON string.
func rnLayers(text []byte, n int) string {
	s := string(text)
	for i := 0; i < n; i++ {
		s = string(rnEnc(s))
	}
	return s
}

// rnJoin writes a list as one text per element (a map is one element).
func rnJoin(root any, sep, prefix, suffix string) string {
	elems, ok := root.([]any)
	if !ok {
		elems = []any{root}
	}
	var sb strings.Builder
	for i, e := range elems {
		if i > 0 && suffix == "" {
			sb.WriteString(sep)
		}
		sb.WriteString(prefix)
		sb.Write(rnEnc(e))
		sb.WriteString(suffix)
	}
	return sb.String()
}

// ---------------------------------------------------------------- oracles

// rnText collects every string and byte slice a value holds, whatever the
// Go spelling (a generic reflective reader, so the oracle shares no holder
// knowledge with the code under test).
func rnText(v any) string {
	var sb strings.Builder
	var walk func(rv reflect.Value, depth int)
	walk = func(rv reflect.Value, depth int) {
		if depth > 40 || !rv.IsValid() {
			return
		}
		switch rv.Kind() {
		case reflect.String:
			sb.WriteString(rv.String())
			sb.WriteByte('\n')
		case reflect.Pointer, reflect.Interface:
			if !rv.IsNil() {
				walk(rv.Elem(), depth+1)
			}
		case reflect.Slice, reflect.Array:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				if rv.Kind() == reflect.Slice {
					sb.Write(rv.Bytes())
					sb.WriteByte('\n')
				}
				return
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), depth+1)
			}
		case reflect.Map:
			for it := rv.MapRange(); it.Next(); {
				walk(it.Key(), depth+1)
				walk(it.Value(), depth+1)
			}
		case reflect.Struct:
			for i := 0; i < rv.NumField(); i++ {
				if rv.Type().Field(i).IsExported() {
					walk(rv.Field(i), depth+1)
				}
			}
		}
	}
	walk(reflect.ValueOf(v), 0)
	// the JSON form too (marshalers write their own text)
	if b, err := json.Marshal(v); err == nil {
		sb.Write(b)
	}
	return sb.String()
}

// rnPeel is the generic JSON tree of an output: text layers (strings, bytes,
// JSON Lines, concatenated values, SSE data lines) are opened, so outputs in
// different Go spellings compare equal when they say the same thing.
func rnPeel(v any) any {
	// text held in any named string / byte-slice type, behind any pointers
	rv := reflect.ValueOf(v)
	for rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) && !rv.IsNil() {
		rv = rv.Elem()
	}
	if rv.IsValid() && rv.Kind() == reflect.String {
		return rnPeelText([]byte(rv.String()), 0)
	}
	if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return rnPeelText(rv.Bytes(), 0)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("unencodable:%v", err)
	}
	return rnPeelGeneric(rnDecode(b), 0)
}

func rnDecode(b []byte) any {
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil
	}
	return v
}

func rnPeelGeneric(g any, depth int) any {
	switch x := g.(type) {
	case string:
		if depth > 12 {
			return x
		}
		return rnPeelText([]byte(x), depth+1)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = rnPeelGeneric(e, depth)
		}
		return out
	}
	return g
}

func rnPeelText(b []byte, depth int) any {
	t := bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if len(t) == 0 {
		return string(b)
	}
	if t[0] == '{' || t[0] == '[' || t[0] == '"' {
		d := json.NewDecoder(bytes.NewReader(t))
		d.UseNumber()
		var vals []any
		for {
			var v any
			err := d.Decode(&v)
			if err == io.EOF {
				break
			}
			if err != nil {
				return string(b)
			}
			vals = append(vals, rnPeelGeneric(v, depth))
		}
		if len(vals) == 1 {
			return vals[0]
		}
		return vals
	}
	if bytes.Contains(t, []byte("data:")) {
		var vals []any
		for _, line := range strings.FieldsFunc(string(t), func(r rune) bool { return r == '\n' || r == '\r' }) {
			if p, ok := strings.CutPrefix(line, "data:"); ok {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				d := rnDecode([]byte(p))
				vals = append(vals, rnPeelGeneric(d, depth))
			}
		}
		return vals
	}
	return string(b)
}

func rnCanon(v any) string { return string(rnEnc(v)) }

// rnExpected is rnRef(T) in the shape rnPeel gives a spelled output: the
// text spellings that always produce a list of values (SSE) are asked for
// as a list.
func rnExpected(t rnTree, spelling string) any {
	ref := rnRef(t.root)
	if strings.HasPrefix(spelling, "sse") {
		if _, isList := ref.([]any); !isList {
			return []any{ref}
		}
	}
	return ref
}

// rnReadable: the text layers of a spelling are within the opening bound.
func rnReadable(spelling string) bool {
	var n int
	for _, p := range []string{"string-layers", "bytes-layers", "list-string-layers"} {
		if rest, ok := strings.CutPrefix(spelling, p); ok {
			_, _ = fmt.Sscanf(rest, "%d", &n)
			if p == "list-string-layers" {
				return n < maxStringUnwrap // a list element is already one layer down
			}
			return n <= maxStringUnwrap
		}
	}
	return true
}

type rnFailures struct {
	byClass map[string]int
	total   int
	samples []string
}

func (f *rnFailures) add(class, sample string) {
	if f.byClass == nil {
		f.byClass = map[string]int{}
	}
	f.byClass[class]++
	f.total++
	if len(f.samples) < 12 {
		f.samples = append(f.samples, class+": "+sample)
	}
}

func (f *rnFailures) report(t *testing.T, what string) {
	t.Helper()
	keys := make([]string, 0, len(f.byClass))
	for k := range f.byClass {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%s: %-28s %d", what, k, f.byClass[k])
	}
	t.Logf("%s: total failures %d", what, f.total)
	for _, s := range f.samples {
		t.Logf("sample: %.300s", s)
	}
	if f.total > 0 {
		t.Errorf("%s: %d failures", what, f.total)
	}
}

// rnRedact is the entry point under test for a body (the Body field of a
// request / response).
func rnRedact(v any) (out any, changed bool) { return redactBody(v) }

// P1 + P2: holder independence and the leak oracle.
func TestR116rnHolderIndependence(t *testing.T) {
	var fails rnFailures
	r := rand.New(rand.NewSource(116))
	seq := 0
	pairs, spelledOK := 0, 0
	for iter := 0; iter < 60; iter++ {
		tree := rnGen(r, &seq, iter%2 == 1)
		for _, sp := range rnSpellings() {
			v, ok := sp.make(tree)
			if !ok {
				continue
			}
			spelledOK++
			pairs++
			out, _ := rnRedact(v)
			text := rnText(out)
			class := sp.name
			if strings.HasPrefix(class, "generic-ptr") || strings.HasPrefix(class, "typed-ptr") {
				class = "pointer-chain"
			}
			for _, s := range tree.secrets {
				if strings.Contains(text, s) && rnReadable(sp.name) {
					fails.add("leak/"+class, fmt.Sprintf("%s: %s survives", sp.name, s))
					break
				}
			}
			if !rnReadable(sp.name) {
				for _, s := range tree.secrets {
					if strings.Contains(text, s) {
						fails.add("leak-unreadable/"+class, fmt.Sprintf("%s: %s survives", sp.name, s))
						break
					}
				}
				continue
			}
			got, want := rnCanon(rnPeel(out)), rnCanon(rnExpected(tree, sp.name))
			if got != want {
				fails.add("differs/"+class, fmt.Sprintf("%s:\n got  %s\n want %s", sp.name, got, want))
				continue
			}
			for _, p := range tree.plain {
				if !strings.Contains(text, p) {
					fails.add("over-redaction/"+class, sp.name+": "+p)
					break
				}
			}
		}
	}
	t.Logf("pairs: %d", pairs)
	fails.report(t, "P1/P2")
}

// A value whose Go type is only a Stringer is not JSON: its text is not read.
func TestR116rnStringerIsNotJSON(t *testing.T) {
	v := rnStringer{`{"tools":[{"type":"mcp","authorization":"S"}]}`}
	out, changed := rnRedact(v)
	if changed {
		t.Fatalf("a Stringer-only value must not be read as JSON: %#v", out)
	}
}

// P2 for cut-off texts: every prefix of every text spelling either redacts
// every planted secret or is replaced.
func TestR116rnCutOffAtEveryByte(t *testing.T) {
	var fails rnFailures
	r := rand.New(rand.NewSource(7))
	seq := 0
	runs := 0
	for iter := 0; iter < 6; iter++ {
		m, secrets, _ := rnGenBody(r, &seq, 1)
		root := any(m)
		if iter%2 == 1 {
			root = []any{m}
		}
		full := rnEnc(root)
		spell := map[string]func(cut []byte) any{
			"bytes":    func(c []byte) any { return c },
			"string":   func(c []byte) any { return string(c) },
			"raw":      func(c []byte) any { return json.RawMessage(c) },
			"layer1":   func(c []byte) any { return rnLayers(c, 1) },
			"layer3":   func(c []byte) any { return rnLayers(c, 3) },
			"sse":      func(c []byte) any { return "data: " + string(c) + "\n\n" },
			"sse-cut":  func(c []byte) any { return "data: " + string(c) },
			"list-str": func(c []byte) any { return []any{string(c)} },
		}
		for name, f := range spell {
			for cut := 0; cut <= len(full); cut += 1 + len(full)/240 {
				runs++
				prefix := full[:cut]
				out, _ := rnRedact(f(prefix))
				text := rnText(out)
				for _, s := range secrets {
					if strings.Contains(text, s) {
						fails.add("leak-cut/"+name, fmt.Sprintf("cut=%d %s", cut, s))
						break
					}
				}
			}
		}
	}
	t.Logf("runs: %d", runs)
	fails.report(t, "cut-off")
}

// ---------------------------------------------------------------- event sinks

type rnEvent struct {
	Tools           any
	ProviderOptions map[string]any
}

type rnToolsEvent struct{ Tools []types.Tool }
type rnToolsPtrEvent struct{ Tools *[]*types.Tool }
type rnToolsMapEvent struct{ Tools map[string]types.Tool }

func rnToolDefs(seq *int) (any, []string) {
	var secrets []string
	s := func() string { *seq++; v := fmt.Sprintf("SECRETVAL%05d", *seq); secrets = append(secrets, v); return v }
	defs := []any{
		map[string]any{"type": "provider-defined", "id": "openai.mcp", "args": map[string]any{"authorization": s(), "headers": map[string]any{"H": s()}}},
		map[string]any{"id": "openai.shell", "args": map[string]any{"environment": map[string]any{"networkPolicy": map[string]any{"domainSecrets": []any{map[string]any{"value": s()}}}}}},
		map[string]any{"id": "google.mcp_server", "args": map[string]any{"headers": map[string]any{"H": s()}}},
	}
	return defs, secrets
}

// P1 for the event Tools field (JSON tool definitions).
func TestR116rnToolsFieldSpellings(t *testing.T) {
	var fails rnFailures
	seq := 0
	defs, secrets := rnToolDefs(&seq)
	typedDefs := func() any {
		var out []rnToolT
		_ = json.Unmarshal(rnEnc(defs), &out)
		return out
	}()
	holders := map[string]any{
		"generic":     defs,
		"typed":       typedDefs,
		"ptr":         rnPtrN(defs, 1),
		"ptr2":        rnPtrN(defs, 2),
		"ptr9":        rnPtrN(defs, 9),
		"ptr-typed3":  rnPtrN(typedDefs, 3),
		"ptr-iface":   rnPtrIface(defs),
		"rawmessage":  json.RawMessage(rnEnc(defs)),
		"*rawmessage": func() any { r := json.RawMessage(rnEnc(defs)); return &r }(),
		"marshaler":   rnMarshalerV{defs},
		"marshaler-p": &rnMarshalerP{defs},
	}
	for name, h := range holders {
		out := redactCredentials(rnEvent{Tools: h}).Tools
		if text := rnText(out); anyContains(text, secrets) {
			fails.add("leak/tools-field", name)
		}
	}
	fails.report(t, "tools field")
}

func anyContains(text string, ss []string) bool {
	for _, s := range ss {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// types.Tool values carry credentials in members the JSON form omits
// (ProviderOptions): found at any depth, the Go type is kept.
func TestR116rnTypedToolsAnywhere(t *testing.T) {
	var fails rnFailures
	mk := func(secret string) types.Tool {
		return types.Tool{Name: "mcp", ProviderID: "openai.mcp", ProviderArgs: map[string]any{"authorization": secret, "server_label": "l"}, ProviderOptions: map[string]any{"authorization": secret + "OPT"}}
	}
	secrets := []string{"SECRETTOOL1", "SECRETTOOL1OPT"}
	one := mk("SECRETTOOL1")
	holders := map[string]any{
		"slice":       []types.Tool{one},
		"slice-ptr":   []*types.Tool{&one},
		"map":         map[string]types.Tool{"a": one},
		"ptr-slice":   &[]types.Tool{one},
		"any-slice":   []any{one},
		"any-ptr":     []any{&one},
		"ptr3-slice":  rnPtrN([]types.Tool{one}, 3),
		"ptr12-slice": rnPtrN([]types.Tool{one}, 12),
		"in-map-body": map[string]any{"tools": []types.Tool{one}, "model": "m"},
		"in-struct":   struct{ Tools []types.Tool }{[]types.Tool{one}},
		"array":       [1]types.Tool{one},
		"nested-map":  map[string]any{"a": map[string]any{"b": []any{one}}},
	}
	for name, h := range holders {
		out, changed := rnRedact(h)
		if text := rnText(out); anyContains(text, secrets) {
			fails.add("leak/typed-tool", name)
			continue
		}
		if !changed {
			fails.add("not-changed/typed-tool", name)
		}
		if _, isMap := h.(map[string]any); !isMap && reflect.TypeOf(out) != reflect.TypeOf(h) {
			fails.add("type-changed/typed-tool", fmt.Sprintf("%s: %T -> %T", name, h, out))
		}
		// the tool's non-credential members survive
		if !strings.Contains(rnText(out), "server_label") {
			fails.add("over-redaction/typed-tool", name)
		}
	}
	// the event field keeps its declared type
	ev := redactCredentials(rnToolsEvent{Tools: []types.Tool{one}})
	if anyContains(rnText(ev.Tools), secrets) {
		fails.add("leak/typed-tool", "event []types.Tool")
	}
	ev2 := redactCredentials(rnToolsPtrEvent{Tools: func() *[]*types.Tool { l := []*types.Tool{&one}; return &l }()})
	if ev2.Tools == nil || anyContains(rnText(ev2.Tools), secrets) {
		fails.add("leak/typed-tool", "event *[]*types.Tool")
	}
	ev3 := redactCredentials(rnToolsMapEvent{Tools: map[string]types.Tool{"a": one}})
	if anyContains(rnText(ev3.Tools), secrets) {
		fails.add("leak/typed-tool", "event map")
	}
	// the original is untouched
	if one.ProviderArgs["authorization"] != "SECRETTOOL1" {
		fails.add("mutated-input", "types.Tool")
	}
	fails.report(t, "typed tools")
}

// P1 for the ProviderOptions field (gateway BYOK).
func TestR116rnProviderOptionsSpellings(t *testing.T) {
	var fails rnFailures
	byok := map[string]any{"openai": map[string]any{"apiKey": "SECRETPO1"}, "l": []any{"SECRETPO2"}}
	secrets := []string{"SECRETPO1", "SECRETPO2"}
	typedGW := struct {
		BYOK map[string]any `json:"byok"`
	}{byok}
	for name, gw := range map[string]any{
		"map":    map[string]any{"byok": byok},
		"typed":  typedGW,
		"ptr":    &typedGW,
		"ptr4":   rnPtrN(map[string]any{"byok": byok}, 4),
		"raw":    json.RawMessage(rnEnc(map[string]any{"byok": byok})),
		"marsh":  rnMarshalerV{map[string]any{"byok": byok}},
		"string": string(rnEnc(map[string]any{"byok": byok})),
	} {
		ev := redactCredentials(rnEvent{ProviderOptions: map[string]any{"gateway": gw, "openai": map[string]any{"apiKey": "PLAINPO"}}})
		text := rnText(ev.ProviderOptions)
		if name != "string" && anyContains(text, secrets) {
			fails.add("leak/provider-options", name)
		}
		if !strings.Contains(text, "PLAINPO") {
			fails.add("over-redaction/provider-options", name)
		}
	}
	fails.report(t, "provider options")
}

// ---------------------------------------------------------------- P3, P4, P5

// P3: every recorded body of the repository's corpora comes out byte for byte
// unchanged as text, and as a decoded Go value the original is returned.
func TestR116rnCorpusUnchangedAndIdentical(t *testing.T) {
	var files, bodies, decoded, changed int
	var notes []string
	_ = filepath.WalkDir("../", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.Contains(p, "testdata") {
			return nil
		}
		ext := filepath.Ext(p)
		if ext != ".json" && ext != ".txt" && ext != ".ndjson" && ext != ".gz" && ext != ".golden" {
			return nil
		}
		if strings.HasSuffix(p, "jsonparser/testdata/fixjson_ts_golden.json") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if ext == ".gz" {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil
			}
			if data, err = io.ReadAll(zr); err != nil {
				return nil
			}
		}
		files++
		units := [][]byte{data}
		if ext == ".ndjson" || ext == ".txt" || ext == ".golden" {
			units = append(units, bytes.Split(data, []byte("\n"))...)
		}
		for _, u := range units {
			bodies++
			for _, v := range []any{string(u), u, json.RawMessage(u)} {
				if _, ch := redactBody(v); ch {
					changed++
					notes = append(notes, fmt.Sprintf("%s: %T", p, v))
				}
			}
			var g any
			dec := json.NewDecoder(bytes.NewReader(u))
			dec.UseNumber()
			if dec.Decode(&g) != nil {
				continue
			}
			rv := reflect.ValueOf(g)
			if rv.Kind() != reflect.Map && rv.Kind() != reflect.Slice {
				continue
			}
			decoded++
			out, ch := redactBody(g)
			if ch || reflect.ValueOf(out).Pointer() != rv.Pointer() {
				changed++
				notes = append(notes, fmt.Sprintf("%s: decoded value not returned as is", p))
			}
		}
		return nil
	})
	t.Logf("corpus: %d files, %d bodies, %d decoded values, %d changed", files, bodies, decoded, changed)
	for i, n := range notes {
		if i < 20 {
			t.Errorf("%s", n)
		}
	}
	if files < 100 {
		t.Fatalf("corpus too small: %d files", files)
	}
}

type rnPlainStruct struct {
	A int
	B []string
	C map[string]any
	D *rnPlainStruct
}

// P4: a value with no credential is returned as it is: same type, same
// pointer for pointer, map and slice kinds, whatever the nesting.
func TestR116rnIdentityWhenNothingChanges(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	seq := 0
	mk := func() any { m, _, _ := rnGenBody(r, &seq, 0); return m }
	nested := &rnPlainStruct{A: 1, B: []string{"x"}, C: map[string]any{"k": []any{1, "two"}}, D: &rnPlainStruct{A: 2}}
	plainList := []any{mk(), mk(), "prose", 3, nil}
	var sp *rnPlainStruct
	values := map[string]any{
		"map": mk(), "list": []any{mk(), mk()}, "struct": *nested, "ptr-struct": nested,
		"typed-nil": sp, "nil": nil, "mixed-list": plainList, "ptr-map": func() any { m := mk(); return &m }(),
		"number-map": map[string]any{"n": 1.5, "i": 3, "s": []int{1, 2}}, "string-plain": "just text", "bytes-plain": []byte("binary\x00"),
		"[DONE]-in-list": []any{"[DONE]"},
	}
	for name, v := range values {
		out, changed := rnRedact(v)
		if changed {
			t.Errorf("%s: changed: %s", name, rnText(out))
			continue
		}
		if reflect.TypeOf(out) != reflect.TypeOf(v) || !reflect.DeepEqual(out, v) {
			t.Errorf("%s: type or value differs: %T %T", name, v, out)
			continue
		}
		switch rv := reflect.ValueOf(v); rv.Kind() {
		case reflect.Map, reflect.Slice, reflect.Pointer:
			if !rv.IsNil() && reflect.ValueOf(out).Pointer() != rv.Pointer() {
				t.Errorf("%s: not the same pointer", name)
			}
		}
	}
}

// Redaction of a changed value never modifies the input, and the byte
// differences of a re-encoded text layer are the redacted values only (key
// order and number text are kept).
func TestR116rnInputUntouchedAndTextShapeKept(t *testing.T) {
	m := map[string]any{"b": 1, "tools": []any{map[string]any{"type": "mcp", "authorization": "SECRETKEEP"}}}
	before := string(rnEnc(m))
	out, changed := rnRedact(m)
	if !changed || string(rnEnc(m)) != before {
		t.Fatalf("changed=%v input=%s", changed, rnEnc(m))
	}
	if strings.Contains(rnText(out), "SECRETKEEP") {
		t.Fatal("leak")
	}
	text := `{"z":1.0,"a":[1,2.50,{"x":"\u003c"}],"tools":[{"type":"mcp","authorization":"SECRETKEEP","server_label":"k"}],"m":1e3}`
	res, ch := redactTextBody([]byte(text))
	want := `{"z":1.0,"a":[1,2.50,{"x":"<"}],"tools":[{"type":"mcp","authorization":"[redacted]","server_label":"k"}],"m":1e3}`
	// a changed value is re-encoded in its own key order with its number text
	if !ch || string(res) != want {
		t.Fatalf("got  %s\nwant %s", res, want)
	}
	// an untouched text is returned byte for byte, formatting included
	plain := " {\"z\" : 1.0 ,\"a\":[ 2.50 ]}\n"
	if res, ch := redactTextBody([]byte(plain)); ch || string(res) != plain {
		t.Fatalf("untouched text changed: %q", res)
	}
}

// P5: allocations are linear in the encoded size: width, depth of plain
// trees and of text layers.
func TestR116rnCostIsLinear(t *testing.T) {
	wide := func(n int) any {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"role": "user", "content": "x"}
		}
		return map[string]any{"messages": items, "tools": []any{map[string]any{"type": "mcp", "authorization": "S"}}}
	}
	deep := func(n int) any {
		var v any = map[string]any{"tools": []any{map[string]any{"type": "mcp", "authorization": "S"}}}
		for i := 0; i < n; i++ {
			v = []any{v}
		}
		return v
	}
	layered := func(n int) any {
		s := string(rnEnc(map[string]any{"tools": []any{map[string]any{"type": "mcp", "authorization": "S"}}}))
		return rnLayers([]byte(s), n%4) + strings.Repeat(" ", n)
	}
	for name, mk := range map[string]func(int) any{"wide": wide, "deep": deep, "layered": layered} {
		small, big := mk(250), mk(1000)
		a := testing.AllocsPerRun(3, func() { redactBody(small) })
		b := testing.AllocsPerRun(3, func() { redactBody(big) })
		if ratio := b / a; ratio > 6 {
			t.Errorf("%s: allocations grew x%.1f for x4 size (%.0f -> %.0f)", name, ratio, a, b)
		}
	}
	// plain trees of any size are processed (the acceptance rule of the budget)
	items := make([]any, 20000)
	for i := range items {
		items[i] = map[string]any{"k": []any{i, "v"}}
	}
	if out, ch := redactBody(map[string]any{"messages": items}); ch || out == nil {
		t.Errorf("plain tree of 20000 maps: changed=%v", ch)
	}
	// a shared-value ladder is replaced through the budget
	var ladder any = map[string]any{"leaf": 1}
	for i := 0; i < 40; i++ {
		ladder = []any{ladder, ladder}
	}
	if out, ch := redactBody(ladder); !ch || out != rnMarker {
		t.Errorf("ladder not replaced: changed=%v", ch)
	}
}

// r116rnSameModuloKeyOrder compares two rendered texts (strconv.Quote form or
// JSON) after reading every JSON value they hold into sorted-key form.
func r116rnSameModuloKeyOrder(a, b string) bool {
	canon := func(s string) string {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			if p, ok := strings.CutPrefix(l, "data: "); ok {
				lines[i] = "data: " + string(canonJSON([]byte(p)))
			}
		}
		s = strings.Join(lines, "\n")
		var vals []string
		d := json.NewDecoder(strings.NewReader(s))
		d.UseNumber()
		for {
			var v any
			if d.Decode(&v) != nil {
				break
			}
			vals = append(vals, string(rnEnc(v)))
		}
		// verify-redact-normal: text left over after the last value (or in front
		// of an SSE) is compared as it is, never dropped
		if len(vals) > 0 && !strings.HasPrefix(strings.TrimSpace(s), "data:") && strings.TrimSpace(s[d.InputOffset():]) == "" {
			return strings.Join(vals, "\n")
		}
		return s
	}
	return canon(a) == canon(b)
}

// The pre-filter is sound (differential): whenever mayRedact says a value is
// clean, the full redaction of the same value changes nothing. Checked over
// generated bodies (with and without credentials), in the compact form, in a
// form that spells every key with \u escapes, and with a key repeated.
func TestR116rnPrefilterIsSound(t *testing.T) {
	r := rand.New(rand.NewSource(99))
	seq := 0
	clean, dirty := 0, 0
	for iter := 0; iter < 400; iter++ {
		m, _, _ := rnGenBody(r, &seq, r.Intn(4))
		forms := []string{string(rnEnc(m)), r115redactEscapeAll(string(rnEnc(m)))}
		if iter%5 == 0 {
			forms = append(forms, `{"tools":[],`+string(rnEnc(m))[1:]) // a repeated key
		}
		for _, text := range forms {
			tree, ok := decodeTree([]byte(text))
			if !ok {
				t.Fatalf("invalid text %s", text)
			}
			_, changed := bodyNode(tree, 0, 0)
			if mayRedact([]byte(text), true, bodyWords...) {
				dirty++
				continue
			}
			clean++
			if changed {
				t.Errorf("pre-filter says clean, redaction changes: %.200s", text)
			}
		}
	}
	t.Logf("clean %d dirty %d", clean, dirty)
	if clean == 0 || dirty == 0 {
		t.Fatal("the generator must produce both")
	}
}

// The same differential over random trees whose keys are drawn from the rule
// vocabulary, escaped and plain, so the clean verdict is exercised too.
func TestR116rnPrefilterIsSoundOnRandomTrees(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	keys := []string{"tools", "requests", "providerOptions", "gateway", "byok", "x", "y", "authorization", "headers", "id", "args", "type", "container", "options"}
	var gen func(d int) any
	gen = func(d int) any {
		switch n := r.Intn(8); {
		case d > 3 || n < 2:
			return []any{"v", "{\"tools\":[]}", "[1]", json.Number("1")}[r.Intn(4)]
		case n < 5:
			l := make([]any, r.Intn(3))
			for i := range l {
				l[i] = gen(d + 1)
			}
			return l
		default:
			m := map[string]any{}
			for i := 0; i < r.Intn(4); i++ {
				m[keys[r.Intn(len(keys))]] = gen(d + 1)
			}
			if r.Intn(4) == 0 {
				m["type"] = []any{"mcp", "shell", "code_interpreter", "mcp_server"}[r.Intn(4)]
			}
			return m
		}
	}
	clean := 0
	for i := 0; i < 3000; i++ {
		text := string(rnEnc(gen(0)))
		if i%3 == 0 {
			text = r115redactEscapeAll(text)
		}
		tree, ok := decodeTree([]byte(text))
		if !ok {
			t.Fatalf("invalid %s", text)
		}
		_, changed := bodyNode(tree, 0, 0)
		if !mayRedact([]byte(text), true, bodyWords...) {
			clean++
			if changed {
				t.Errorf("clean but changed: %.200s", text)
			}
		}
		// the object-root verdict used for texts
		if text[0] == '{' && !mayRedact([]byte(text), false, bodyWords...) {
			tree, _ := decodeTree([]byte(text))
			if _, ch := redactRoot(tree, scopeBody); ch {
				t.Errorf("object clean but changed: %.200s", text)
			}
		}
	}
	t.Logf("clean verdicts: %d", clean)
}

// A key repeated at a rule position: the decoded view keeps the last value,
// the raw text still carries the first, so the text is re-encoded from the
// view (the earlier value is dropped), whichever of the two holds the
// credential.
func TestR116rnRepeatedKeysAtRulePositions(t *testing.T) {
	texts := []string{
		`{"tools":[{"type":"mcp","authorization":"SECRETDUP"}],"tools":[]}`,
		`{"tools":[],"tools":[{"type":"mcp","authorization":"SECRETDUP"}]}`,
		`{"tools":[{"type":"mcp","authorization":"SECRETDUP","authorization":"x"}]}`,
		`{"tools":[{"type":"mcp","headers":{"A":"SECRETDUP"},"headers":{}}]}`,
		`{"tools":[{"type":"mcp","headers":{"A":"SECRETDUP","A":"y"}}]}`,
		`{"tools":[{"id":"openai.mcp","args":{"authorization":"SECRETDUP"},"args":{}}]}`,
		`{"providerOptions":{"gateway":{"byok":{"a":"SECRETDUP"}}},"providerOptions":{}}`,
		`{"providerOptions":{"gateway":{"byok":{"a":"SECRETDUP"},"byok":{}}}}`,
		`{"providerOptions":{"gateway":{"byok":{"a":"SECRETDUP","a":"z"}}}}`,
		`{"requests":[{"options":{"providerOptions":{"gateway":{"byok":{"a":"SECRETDUP"}}}}}],"requests":[]}`,
		`{"tools":[{"type":"shell","environment":{"network_policy":{"domain_secrets":[{"value":"SECRETDUP"}]},"network_policy":{}}}]}`,
		`[{"tools":[{"type":"mcp","authorization":"SECRETDUP"}],"tools":[]}]`,
	}
	for i, text := range texts {
		for name, v := range map[string]any{"string": text, "bytes": []byte(text), "layer": rnLayers([]byte(text), 1), "sse": "data: " + text + "\n\n"} {
			out, _ := redactBody(v)
			if strings.Contains(rnText(out), "SECRETDUP") {
				t.Errorf("text %d (%s): the repeated key leaks: %.200s", i, name, rnText(out))
			}
		}
	}
}

// The metadata containers of an event (Request / Response / FinalResponse /
// Steps), whatever Go spelling holds them: the Body inside is redacted.
func TestR116rnMetadataContainersAnySpelling(t *testing.T) {
	var fails rnFailures
	secret := "SECRETMETA1"
	body := func() any {
		return map[string]any{"tools": []any{map[string]any{"type": "mcp", "authorization": secret}}}
	}
	resp := types.StepResponse{ID: "r", Body: body(), Headers: map[string]string{"Authorization": secret}}
	holders := map[string]any{
		"struct":        resp,
		"ptr":           &resp,
		"ptr2":          rnPtrN(resp, 2),
		"ptr9":          rnPtrN(resp, 9),
		"ptr-iface-ptr": rnPtrIface(resp),
		"list":          []types.StepResponse{resp},
		"list-ptr":      []*types.StepResponse{&resp},
		"any-list":      []any{resp, &resp},
		"ptr-list":      &[]types.StepResponse{resp},
		"list-ptr2":     []any{rnPtrN(resp, 3)},
	}
	type ev struct{ Response any }
	for name, h := range holders {
		out := redactCredentials(ev{Response: h}).Response
		if strings.Contains(rnText(out), secret) {
			fails.add("leak/metadata", name)
		}
	}
	fails.report(t, "metadata containers")
}
