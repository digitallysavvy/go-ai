package telemetry

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117, slice telemetry: one generated oracle over holder shapes x event
// positions. The secret is planted at a credential position inside a holder
// built from: 84 embedding chains (exported / unexported, value / pointer, one
// to three levels) per planted key, hand-written holders with unexported
// state, and every runtime wrapper (pointer, slice, array, map with each key
// kind, interface) up to two deep. The oracle is one function: no secret
// substring is reachable by a subscriber of the delivered event (every string,
// key and byte slice incl. unexported fields, base64 / base64url layers, and
// the text of every Error / String / MarshalJSON / LogValue / Format method),
// non-secret members are kept, the caller's value is byte-identical after (deep
// snapshot incl. unexported fields and Go types), no panic.

const r117telKeep = "keepme-117"

type r117telRoot struct {
	name  string
	v     any
	empty bool // holds no secret (nil embedded pointer)
	// hidden: the secret is only in state the JSON form does not show
	hidden bool
}

type r117telTK struct{ s string }

func (k r117telTK) MarshalText() ([]byte, error) { return []byte(k.s), nil }

// ---- hand-written holders with unexported state ----

type r117telAcc[X any] struct {
	v    X
	Keep string
}

func (a r117telAcc[X]) Get() X { return a.v }

type r117telMJ[X any] struct {
	v    X
	key  string
	Keep string
}

func (a r117telMJ[X]) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{a.key: a.v, "keep": a.Keep})
}

type r117telStr[X any] struct{ v X }

func (a r117telStr[X]) String() string { b, _ := json.Marshal(a.v); return string(b) }

type r117telErrH[X any] struct{ v X }

func (a r117telErrH[X]) Error() string { b, _ := json.Marshal(a.v); return string(b) }

type r117telLV[X any] struct{ v X }

func (a r117telLV[X]) LogValue() slog.Value {
	b, _ := json.Marshal(a.v)
	return slog.StringValue(string(b))
}

type r117telFmt[X any] struct{ v X }

func (a r117telFmt[X]) Format(s fmt.State, _ rune) { b, _ := json.Marshal(a.v); _, _ = s.Write(b) }

type r117telTM[X any] struct{ v X }

func (a r117telTM[X]) MarshalText() ([]byte, error) { b, _ := json.Marshal(a.v); return b, nil }

type r117telBox[X any] struct {
	Items []X `json:"items"`
}
type r117telNS[X any] []X
type r117telNM[X any] map[string]X

// the planted value is wrapped under key: {key: x, keep}
func r117telSpecials[X any](key string, x X) []r117telRoot {
	obj := map[string]any{key: x, "keep": r117telKeep}
	_ = obj
	return []r117telRoot{
		{name: "map", v: map[string]any{key: x, "keep": r117telKeep}},
		{name: "named-map", v: r117telNM[any]{key: x, "keep": r117telKeep}},
		{name: "mj", v: r117telMJ[X]{v: x, key: key, Keep: r117telKeep}},
		{name: "mj-ptr", v: &r117telMJ[X]{v: x, key: key, Keep: r117telKeep}},
		{name: "mj-any-slice", v: []any{r117telMJ[X]{v: x, key: key, Keep: r117telKeep}}},
		{name: "tm", v: r117telTM[map[string]any]{v: map[string]any{key: x, "keep": r117telKeep}}},
		{name: "acc", v: r117telAcc[map[string]any]{v: map[string]any{key: x}, Keep: r117telKeep}, hidden: true},
		{name: "acc-ptr", v: &r117telAcc[map[string]any]{v: map[string]any{key: x}, Keep: r117telKeep}, hidden: true},
		{name: "str", v: r117telStr[map[string]any]{v: map[string]any{key: x}}, hidden: true},
		{name: "err", v: r117telErrH[map[string]any]{v: map[string]any{key: x}}, hidden: true},
		{name: "lv", v: r117telLV[map[string]any]{v: map[string]any{key: x}}, hidden: true},
		{name: "fmt", v: r117telFmt[map[string]any]{v: map[string]any{key: x}}, hidden: true},
	}
}

// ---- runtime wrappers ----

type r117telWrap struct {
	name string
	f    func(v reflect.Value) reflect.Value
}

func r117telWraps() []r117telWrap {
	mapOf := func(k reflect.Type, key func() reflect.Value) func(v reflect.Value) reflect.Value {
		return func(v reflect.Value) reflect.Value {
			m := reflect.MakeMap(reflect.MapOf(k, v.Type()))
			m.SetMapIndex(key(), v)
			return m
		}
	}
	return []r117telWrap{
		{"ptr", func(v reflect.Value) reflect.Value { p := reflect.New(v.Type()); p.Elem().Set(v); return p }},
		{"slice", func(v reflect.Value) reflect.Value {
			s := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1)
			s.Index(0).Set(v)
			return s
		}},
		{"array", func(v reflect.Value) reflect.Value {
			a := reflect.New(reflect.ArrayOf(1, v.Type())).Elem()
			a.Index(0).Set(v)
			return a
		}},
		{"anyslice", func(v reflect.Value) reflect.Value { return reflect.ValueOf([]any{v.Interface()}) }},
		{"anymap", func(v reflect.Value) reflect.Value { return reflect.ValueOf(map[string]any{"k": v.Interface()}) }},
		{"mapS", mapOf(reflect.TypeOf(""), func() reflect.Value { return reflect.ValueOf("k") })},
		{"mapI", mapOf(reflect.TypeOf(0), func() reflect.Value { return reflect.ValueOf(7) })},
		{"mapU8", mapOf(reflect.TypeOf(uint8(0)), func() reflect.Value { return reflect.ValueOf(uint8(3)) })},
		{"mapTK", mapOf(reflect.TypeOf(r117telTK{}), func() reflect.Value { return reflect.ValueOf(r117telTK{"k"}) })},
		{"mapBool", mapOf(reflect.TypeOf(true), func() reflect.Value { return reflect.ValueOf(true) })},
		{"mapStruct", mapOf(reflect.TypeOf(struct{ A int }{}), func() reflect.Value { return reflect.ValueOf(struct{ A int }{1}) })},
	}
}

func r117telApply(v any, names []int) (any, string) {
	ws := r117telWraps()
	rv := reflect.ValueOf(v)
	var parts []string
	for _, i := range names {
		rv = ws[i].f(rv)
		parts = append(parts, ws[i].name)
	}
	return rv.Interface(), strings.Join(parts, "/")
}

// ---- the oracle ----

func r117telUnlock(rv reflect.Value) reflect.Value {
	if !rv.CanAddr() {
		if !rv.CanInterface() {
			return rv // read-only and not addressable: strings and bytes stay readable, methods cannot be called
		}
		cp := reflect.New(rv.Type()).Elem()
		cp.Set(rv)
		rv = cp
	}
	return reflect.NewAt(rv.Type(), unsafe.Pointer(rv.UnsafeAddr())).Elem()
}

var r117telMethodTypes = []reflect.Type{
	reflect.TypeOf((*error)(nil)).Elem(),
	reflect.TypeOf((*fmt.Stringer)(nil)).Elem(),
	reflect.TypeOf((*json.Marshaler)(nil)).Elem(),
	reflect.TypeOf((*slog.LogValuer)(nil)).Elem(),
	reflect.TypeOf((*fmt.Formatter)(nil)).Elem(),
}

// r117telReach returns every text a subscriber can read out of v.
func r117telReach(v any) string {
	var b strings.Builder
	type key struct {
		p uintptr
		t reflect.Type
		n int
	}
	seen := map[key]bool{}
	add := func(s string) {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	var walk func(rv reflect.Value, depth int)
	walk = func(rv reflect.Value, depth int) {
		if !rv.IsValid() || depth > 200 {
			return
		}
		if rv.Kind() != reflect.Interface && rv.Type().Kind() != reflect.Invalid {
			if rv.CanAddr() || true {
				u := r117telUnlock(rv)
				for _, mt := range r117telMethodTypes {
					if u.Type().Implements(mt) || reflect.PointerTo(u.Type()).Implements(mt) {
						func() {
							defer func() { _ = recover() }()
							x := u.Interface()
							add(fmt.Sprintf("%+v", x))
							if m, ok := x.(json.Marshaler); ok {
								if enc, err := m.MarshalJSON(); err == nil {
									add(string(enc))
								}
							}
						}()
						break
					}
				}
				rv = u
			}
		}
		switch rv.Kind() {
		case reflect.String:
			add(rv.String())
		case reflect.Pointer, reflect.Interface:
			if rv.IsNil() {
				return
			}
			if rv.Kind() == reflect.Pointer {
				k := key{rv.Pointer(), rv.Type(), 0}
				if seen[k] {
					return
				}
				seen[k] = true
			}
			walk(rv.Elem(), depth+1)
		case reflect.Struct:
			for i := 0; i < rv.NumField(); i++ {
				walk(rv.Field(i), depth+1)
			}
		case reflect.Map:
			if rv.IsNil() {
				return
			}
			k := key{rv.Pointer(), rv.Type(), 0}
			if seen[k] {
				return
			}
			seen[k] = true
			for it := rv.MapRange(); it.Next(); {
				walk(it.Key(), depth+1)
				walk(it.Value(), depth+1)
			}
		case reflect.Slice, reflect.Array:
			if rv.Kind() == reflect.Slice {
				if rv.IsNil() {
					return
				}
				k := key{rv.Pointer(), rv.Type(), rv.Len()}
				if seen[k] {
					return
				}
				seen[k] = true
				if rv.Type().Elem().Kind() == reflect.Uint8 {
					add(string(rv.Bytes()))
					return
				}
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), depth+1)
			}
		}
	}
	walk(reflect.ValueOf(v), 0)
	func() {
		defer func() { _ = recover() }()
		if enc, err := json.Marshal(v); err == nil {
			add(string(enc))
		}
	}()
	func() {
		defer func() { _ = recover() }()
		add(fmt.Sprintf("%+v", v))
	}()
	return b.String()
}

func r117telHas(text string) bool {
	if strings.Contains(r115redactNormalize(text), r115redactMarker) {
		return true
	}
	// base64 / base64url layers of any token
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '/' || r == '-' || r == '_' || r == '=')
	}) {
		if len(tok) < 16 {
			continue
		}
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
			if d, err := enc.DecodeString(tok); err == nil && r117telHas(string(d)) {
				return true
			}
		}
	}
	return false
}

// r117telSnap is a deep, deterministic dump with Go types and unexported fields.
func r117telSnap(v any) string {
	var b strings.Builder
	seen := map[uintptr]int{}
	var walk func(rv reflect.Value, depth int)
	walk = func(rv reflect.Value, depth int) {
		if !rv.IsValid() {
			b.WriteString("<invalid>")
			return
		}
		if depth > 300 {
			b.WriteString("<deep>")
			return
		}
		rv = r117telUnlock(rv)
		fmt.Fprintf(&b, "(%s)", rv.Type())
		switch rv.Kind() {
		case reflect.Pointer, reflect.Interface:
			if rv.IsNil() {
				b.WriteString("nil")
				return
			}
			if rv.Kind() == reflect.Pointer {
				if n, ok := seen[rv.Pointer()]; ok {
					fmt.Fprintf(&b, "<cycle %d>", n)
					return
				}
				seen[rv.Pointer()] = len(seen)
			}
			b.WriteString("&")
			walk(rv.Elem(), depth+1)
		case reflect.Struct:
			b.WriteString("{")
			for i := 0; i < rv.NumField(); i++ {
				b.WriteString(rv.Type().Field(i).Name + ":")
				walk(rv.Field(i), depth+1)
				b.WriteString(",")
			}
			b.WriteString("}")
		case reflect.Map:
			if rv.IsNil() {
				b.WriteString("nil")
				return
			}
			var parts []string
			for it := rv.MapRange(); it.Next(); {
				var kb, vb strings.Builder
				sb := b
				_ = sb
				kb.WriteString(r117telSnap(it.Key().Interface()))
				vb.WriteString(r117telSnapV(it.Value()))
				parts = append(parts, kb.String()+"=>"+vb.String())
			}
			sort.Strings(parts)
			b.WriteString("map[" + strings.Join(parts, ";") + "]")
		case reflect.Slice, reflect.Array:
			if rv.Kind() == reflect.Slice && rv.IsNil() {
				b.WriteString("nil")
				return
			}
			if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
				fmt.Fprintf(&b, "%q", rv.Bytes())
				return
			}
			b.WriteString("[")
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), depth+1)
				b.WriteString(",")
			}
			b.WriteString("]")
		case reflect.String:
			fmt.Fprintf(&b, "%q", rv.String())
		case reflect.Func, reflect.Chan:
			b.WriteString("<f>")
		default:
			fmt.Fprintf(&b, "%v", rv)
		}
	}
	walk(reflect.ValueOf(&v).Elem(), 0)
	return b.String()
}

func r117telSnapV(rv reflect.Value) string {
	cp := reflect.New(rv.Type()).Elem()
	cp.Set(rv)
	return r117telSnap(cp.Interface())
}

// ---- positions ----

type r117telPos struct {
	name  string
	place func(h any) any // returns an event value
	get   func(ev any) any
}

func r117telPositions() []r117telPos {
	return []r117telPos{
		{"Request.Body", func(h any) any { return r116c3Event{Request: types.StepRequest{Body: h}} }, func(e any) any { return e.(r116c3Event).Request }},
		{"Response.Body", func(h any) any { return r116c3Event{Response: types.StepResponse{Body: h}} }, func(e any) any { return e.(r116c3Event).Response }},
		{"FinalResponse.Body", func(h any) any { return r116c3Event{FinalResponse: types.StepResponse{Body: h}} }, func(e any) any { return e.(r116c3Event).FinalResponse }},
		{"Steps.Request.Body", func(h any) any {
			return r116c3Event{Steps: []types.StepResult{{Request: types.StepRequest{Body: h}}}}
		}, func(e any) any { return e.(r116c3Event).Steps }},
		{"Steps.Response.Body", func(h any) any {
			return r116c3Event{Steps: []types.StepResult{{Response: types.StepResponse{Body: h}}}}
		}, func(e any) any { return e.(r116c3Event).Steps }},
		{"HiddenEvent.Request.Body", func(h any) any {
			return r116c3HiddenEvent{r116c3baseEvent: r116c3baseEvent{Request: types.StepRequest{Body: h}}}
		}, func(e any) any { return e.(r116c3HiddenEvent).Request }},
		{"HiddenPtrEvent.Request.Body", func(h any) any {
			return r116c3HiddenPtrEvent{r116c3baseEvent: &r116c3baseEvent{Request: types.StepRequest{Body: h}}}
		}, func(e any) any { return e.(r116c3HiddenPtrEvent).Request }},
		{"NamedEvent.Request.Body", func(h any) any {
			return r116c3NamedEvent{Request: types.StepRequest{Body: h}}
		}, func(e any) any { return e.(r116c3NamedEvent).Request }},
		{"*Event.Request.Body", func(h any) any {
			return &r116c3Event{Request: types.StepRequest{Body: h}}
		}, func(e any) any { return e.(*r116c3Event).Request }},
		{"FinalStep.Request.Body", func(h any) any {
			return r116c3Event{FinalStep: &types.StepResult{Request: types.StepRequest{Body: h}}}
		}, func(e any) any { return e.(r116c3Event).FinalStep }},
	}
}

func r117telToolsList() []any {
	return []any{map[string]any{"type": "function", "name": "f"}, map[string]any{"type": "mcp", "server_label": "l", "authorization": r115redactMarker}}
}

func r117telByok() map[string]any {
	return map[string]any{"openai": []any{map[string]any{"apiKey": r115redactMarker}}}
}

// r117telExpect is the independent reference: the JSON form of the value has
// the secret at a body position (an object with the rule's path from the
// root, a list of such, or a text holding one).
func r117telExpect(enc []byte, depth int) bool {
	var v any
	d := json.NewDecoder(bytes.NewReader(enc))
	if d.Decode(&v) != nil {
		return false
	}
	var node func(v any, depth int) bool
	node = func(v any, depth int) bool {
		switch x := v.(type) {
		case map[string]any:
			if ts, ok := x["tools"].([]any); ok {
				for _, t := range ts {
					if m, ok := t.(map[string]any); ok && m["type"] == "mcp" {
						if s, _ := m["authorization"].(string); strings.Contains(s, r115redactMarker) {
							return true
						}
					}
				}
			}
			if po, ok := x["providerOptions"].(map[string]any); ok {
				if g, ok := po["gateway"].(map[string]any); ok && strings.Contains(fmt.Sprint(g["byok"]), r115redactMarker) {
					return true
				}
			}
		case []any:
			for _, e := range x {
				if node(e, depth+1) {
					return true
				}
			}
		case string:
			if depth < 3 {
				return r117telExpect([]byte(x), depth+1)
			}
		}
		return false
	}
	return node(v, depth)
}

// r117telCheck runs one case through redactCredentials and applies the oracle.
func r117telCheck(t *testing.T, label string, ev any, get func(any) any, expectSecret bool) bool {
	t.Helper()
	before := r117telSnap(ev)
	var out any
	var panicked any
	func() {
		defer func() { panicked = recover() }()
		out = r117telRedact(ev)
	}()
	if panicked != nil {
		t.Errorf("%s: panic %v", label, panicked)
		return false
	}
	if after := r117telSnap(ev); after != before {
		t.Errorf("%s: the caller's value was modified", label)
		return false
	}
	if !expectSecret {
		return true
	}
	if r117telHas(r117telReach(get(out))) {
		t.Errorf("%s: secret reachable by the subscriber", label)
		return false
	}
	return true
}

func r117telRedact(ev any) any {
	switch e := ev.(type) {
	case r116c3Event:
		return redactCredentials(e)
	case r116c3HiddenEvent:
		return redactCredentials(e)
	case r116c3HiddenPtrEvent:
		return redactCredentials(e)
	case r116c3NamedEvent:
		return redactCredentials(e)
	case *r116c3Event:
		return redactCredentials(e)
	}
	panic("event type")
}

func r117telStride() int {
	if raceBuild {
		return 7
	}
	return 1
}

// roots x wrappers x positions, planted in a tools body
func TestR117telGeneratedBodyHolders(t *testing.T) {
	var roots []r117telRoot
	roots = append(roots, r117telChains_tools(r117telToolsList())...)
	roots = append(roots, r117telSpecials("tools", r117telToolsList())...)
	// text leaves
	body := func() string {
		return `{"model":"m","tools":` + mustJSON(r117telToolsList()) + `,"keep":"` + r117telKeep + `"}`
	}
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	encU := func(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }
	roots = append(roots,
		r117telRoot{name: "text/string", v: body()},
		r117telRoot{name: "text/bytes", v: []byte(body())},
		r117telRoot{name: "text/raw", v: json.RawMessage(body())},
		r117telRoot{name: "text/b64", v: enc(body())},
		r117telRoot{name: "text/b64url-bytes", v: []byte(encU(body()))},
		r117telRoot{name: "text/jsonstring-of-json", v: mustJSON(body())},
		r117telRoot{name: "text/crlf-sse", v: "data: " + body() + "\r\n\r\ndata: [DONE]\r\n\r\n"},
		r117telRoot{name: "text/truncated", v: body()[:len(body())-9]},
	)
	pos := r117telPositions()
	ws := r117telWraps()
	runs, fails, asserted := 0, 0, 0
	idx := 0
	for _, root := range roots {
		// wrapper sequences: none, one, two
		seqs := [][]int{nil}
		for i := range ws {
			seqs = append(seqs, []int{i})
		}
		for i := range ws {
			for j := range ws {
				seqs = append(seqs, []int{i, j})
			}
		}
		for _, seq := range seqs {
			idx++
			if len(seq) == 2 && idx%r117telStride() != 0 {
				continue
			}
			h, wn := r117telApply(root.v, seq)
			var encd []byte
			var err error
			func() {
				defer func() { _ = recover() }()
				encd, err = json.Marshal(h)
			}()
			expect := !root.empty && (root.hidden || (err == nil && r117telExpect(encd, 0)))
			if strings.HasPrefix(root.name, "text/") && !root.hidden {
				expect = !root.empty && strings.Contains(r117telReach(h), r115redactMarker) && r117telTextPosition(root.name, wn)
			}
			for pi, p := range pos {
				if len(seq) == 2 && pi%2 != idx%2 {
					continue
				}
				runs++
				label := fmt.Sprintf("%s / %s / %s", p.name, root.name, wn)
				if root.hidden {
					// the secret is only in state the JSON form does not show: reported by
					// TestR117telHiddenState, not asserted here
					continue
				}
				if expect {
					asserted++
				}
				if !r117telCheck(t, label, p.place(h), p.get, expect) {
					fails++
					if fails > 40 {
						t.Fatalf("too many failures")
					}
				}
			}
		}
	}
	t.Logf("%d runs (%d with the secret in a body position) over %d roots", runs, asserted, len(roots))
	if runs < 2000 || asserted < 1500 {
		t.Fatalf("only %d runs", runs)
	}
}

func r117telTextPosition(root, wrap string) bool {
	// a text is a body position when it is the body, or an element of a list of bodies
	return wrap == "" || wrap == "ptr" || wrap == "slice" || wrap == "array" || wrap == "anyslice" || wrap == "slice/slice" || wrap == "ptr/slice"
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// byok: the holder is the value of providerOptions.gateway (call options) or
// sits under the same path of a wire body.
func TestR117telGeneratedByokHolders(t *testing.T) {
	var roots []r117telRoot
	roots = append(roots, r117telChains_byok(r117telByok())...)
	roots = append(roots, r117telSpecials("byok", r117telByok())...)
	ws := r117telWraps()
	places := []r117telPos{
		{"ProviderOptions.gateway", func(h any) any { return r116c3Event{ProviderOptions: map[string]any{"gateway": h}} }, func(e any) any { return e.(r116c3Event).ProviderOptions }},
		{"Request.Body providerOptions.gateway", func(h any) any {
			return r116c3Event{Request: types.StepRequest{Body: map[string]any{"providerOptions": map[string]any{"gateway": h}}}}
		}, func(e any) any { return e.(r116c3Event).Request }},
		{"Steps.Response.Body providerOptions.gateway", func(h any) any {
			return r116c3Event{Steps: []types.StepResult{{Response: types.StepResponse{Body: map[string]any{"providerOptions": map[string]any{"gateway": h}}}}}}
		}, func(e any) any { return e.(r116c3Event).Steps }},
	}
	runs, asserted, fails := 0, 0, 0
	idx := 0
	for _, root := range roots {
		if root.hidden {
			continue
		}
		seqs := [][]int{nil}
		for i := range ws {
			seqs = append(seqs, []int{i})
		}
		for i := range ws {
			for j := range ws {
				seqs = append(seqs, []int{i, j})
			}
		}
		for _, seq := range seqs {
			idx++
			if len(seq) == 2 && idx%r117telStride() != 0 {
				continue
			}
			h, wn := r117telApply(root.v, seq)
			// byok accepts any JSON shape under the byok key: expect the secret gone whenever
			// the JSON form of the gateway value has an object with a byok key
			var encd []byte
			func() {
				defer func() { _ = recover() }()
				encd, _ = json.Marshal(h)
			}()
			expect := !root.empty && r117telByokShape(encd)
			for _, p := range places {
				runs++
				if expect {
					asserted++
				}
				if !r117telCheck(t, p.name+" / "+root.name+" / "+wn, p.place(h), p.get, expect) {
					fails++
					if fails > 40 {
						t.Fatalf("too many failures")
					}
				}
			}
		}
	}
	t.Logf("%d runs (%d asserted)", runs, asserted)
	if asserted < 500 {
		t.Fatalf("only %d asserted", asserted)
	}
}

func r117telByokShape(enc []byte) bool {
	var v any
	if json.Unmarshal(enc, &v) != nil {
		return false
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	b, ok := m["byok"]
	return ok && strings.Contains(fmt.Sprint(b), r115redactMarker)
}

// tools: a provider tool (secret in ProviderArgs / ProviderOptions) held by
// every holder, at the call's Tools: the whole Go value is read.
func TestR117telGeneratedToolHolders(t *testing.T) {
	tools := []types.Tool{r116c3ToolMCP(), r116c3ToolShell()}
	var roots []r117telRoot
	for _, x := range []any{tools[0], tools[1], tools} {
		roots = append(roots, r117telChains_tools(x)...)
		roots = append(roots, r117telChains_byok(x)...)
		roots = append(roots, r117telSpecials("tools", x)...)
	}
	ws := r117telWraps()
	runs, fails := 0, 0
	idx := 0
	for _, root := range roots {
		if root.hidden || root.empty {
			continue
		}
		for si := -1; si < len(ws); si++ {
			idx++
			var seq []int
			if si >= 0 {
				seq = []int{si}
			}
			h, wn := r117telApply(root.v, seq)
			runs++
			if !r117telCheck(t, "Tools / "+root.name+" / "+wn, r116c3Event{Tools: h},
				func(e any) any { return e.(r116c3Event).Tools }, true) {
				fails++
				if fails > 40 {
					t.Fatalf("too many failures")
				}
			}
		}
	}
	t.Logf("%d runs", runs)
}

// Secrets held only in state the JSON form does not show (an unexported field
// read by an accessor, String, Error, LogValue or Format).
func TestR117telHiddenState(t *testing.T) {
	leaks := map[string][]string{}
	for _, c := range []struct {
		pos string
		key string
		x   any
		put func(h any) any
		get func(any) any
	}{
		{"Request.Body (wire body)", "tools", r117telToolsList(), r117telPositions()[0].place, r117telPositions()[0].get},
		{"Tools (provider tool)", "tools", r116c3ToolMCP(), func(h any) any { return r116c3Event{Tools: h} }, func(e any) any { return e.(r116c3Event).Tools }},
	} {
		for _, root := range r117telSpecials(c.key, c.x) {
			if !root.hidden {
				continue
			}
			ev := c.put(root.v)
			before := r117telSnap(ev)
			out := r117telRedact(ev)
			if r117telSnap(ev) != before {
				t.Errorf("%s / %s: the caller's value was modified", c.pos, root.name)
			}
			if r117telHas(r117telReach(c.get(out))) {
				leaks[c.pos] = append(leaks[c.pos], root.name)
			}
		}
	}
	for pos, names := range leaks {
		t.Errorf("%s: the secret held in unexported state reaches the subscriber through %v", pos, names)
	}
}

// Every Fire entry point that carries a body, call options or tools: the
// generated holders reach the diagnostic subscriber (which sees every event
// after the filter) through the real dispatch.
func TestR117telGeneratedThroughEveryFireEntryPoint(t *testing.T) {
	var got []any
	unsub := SubscribeDiagnostic(func(_ context.Context, msg DiagnosticMessage) error {
		got = append(got, msg.Event)
		return nil
	})
	defer unsub()
	set := &Settings{IsEnabled: Bool(true)}
	ctx := context.Background()
	fireBody := func(h any) {
		req, resp := types.StepRequest{Body: h}, types.StepResponse{Body: h}
		step := types.StepResult{Request: req, Response: resp}
		FireOnStepFinish(ctx, TelemetryStepFinishEvent{Settings: set, CallID: "c", Request: req, Response: resp})
		FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: "c", Request: req, Response: resp})
		FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: "c", Request: req, FinalResponse: resp, Steps: []types.StepResult{step}, FinalStep: &step})
		FireOnFinish(ctx, TelemetryFinishEvent{Settings: set, CallID: "c", FinalResponse: resp, Steps: []types.StepResult{step}})
		FireOnAbort(ctx, TelemetryAbortEvent{Settings: set, CallID: "c", Steps: []types.StepResult{step}})
		FireOnDecideEnd(ctx, DecideEndEvent{DecideStartEvent: DecideStartEvent{Settings: set, CallID: "c"}, Response: resp})
		FireOnDecisionModelCallEnd(ctx, DecisionModelCallEndEvent{DecisionModelCallStartEvent: DecisionModelCallStartEvent{Settings: set, CallID: "c"}, Response: resp})
		FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: ExtractStartEvent{Settings: set, CallID: "c"}, Response: resp})
		FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: set, CallID: "c"}, Response: resp})
	}
	fireOptions := func(h any) {
		po := map[string]any{"gateway": h}
		FireOnStart(ctx, TelemetryStartEvent{Settings: set, CallID: "c", ProviderOptions: po})
		FireOnDecideStart(ctx, DecideStartEvent{Settings: set, CallID: "c", ProviderOptions: po})
		FireOnExtractStart(ctx, ExtractStartEvent{Settings: set, CallID: "c", ProviderOptions: po})
	}
	fireTools := func(h any) {
		FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: set, CallID: "c", Tools: h})
	}
	var roots []r117telRoot
	roots = append(roots, r117telChains_tools(r117telToolsList())...)
	roots = append(roots, r117telSpecials("tools", r117telToolsList())...)
	byok := append(r117telChains_byok(r117telByok()), r117telSpecials("byok", r117telByok())...)
	tool := r117telChains_tools(r116c3ToolMCP())
	ws := r117telWraps()
	runs := 0
	check := func(label string, h any, hidden bool) {
		got = nil
		var panicked any
		func() {
			defer func() { panicked = recover() }()
			switch label[:4] {
			case "body":
				fireBody(h)
			case "opti":
				fireOptions(h)
			default:
				fireTools(h)
			}
		}()
		if panicked != nil {
			t.Errorf("%s: panic %v", label, panicked)
			return
		}
		if hidden {
			return
		}
		for _, e := range got {
			if r117telHas(r117telReach(e)) {
				t.Errorf("%s: secret reachable by a subscriber (%T)", label, e)
				return
			}
		}
		runs++
	}
	stride := 1 + r117telStride()
	for i, r := range roots {
		for k := -1; k < len(ws); k++ {
			if (i+k)%stride != 0 {
				continue
			}
			h := r.v
			wn := ""
			if k >= 0 {
				h, wn = r117telApply(r.v, []int{k})
			}
			if r.hidden {
				continue
			}
			var encd []byte
			func() {
				defer func() { _ = recover() }()
				encd, _ = json.Marshal(h)
			}()
			check("body "+r.name+"/"+wn, h, r.empty || !r117telExpect(encd, 0))
		}
	}
	for i, r := range byok {
		if r.hidden || (i%stride != 0) {
			continue
		}
		var encd []byte
		func() {
			defer func() { _ = recover() }()
			encd, _ = json.Marshal(r.v)
		}()
		check("opti "+r.name, r.v, r.empty || !r117telByokShape(encd))
	}
	for i, r := range tool {
		if i%stride != 0 {
			continue
		}
		check("tool "+r.name, r.v, r.empty)
	}
	t.Logf("%d dispatch runs", runs)
	if runs < 100 {
		t.Fatalf("only %d runs", runs)
	}
}
