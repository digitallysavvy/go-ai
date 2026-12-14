package adversarial

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Group names a family of kinds; an Entry lists the groups it accepts.
const (
	GroupMap       = "map"
	GroupSlice     = "slice"
	GroupPointer   = "pointer"
	GroupStruct    = "struct"
	GroupTypedNil  = "typednil"
	GroupMarshaler = "marshaler"
	GroupBytes     = "bytes"
	GroupNumber    = "number"
	GroupDeep      = "deep"
	GroupShared    = "shared"
	GroupFunc      = "func"
	GroupRefLoop   = "refloop"
	GroupOrdinary  = "ordinary"
	GroupSchema    = "schema" // wrapper kinds from schemakinds (or a package's own)
)

// Verdict is what encoding/json says about a value.
type Verdict string

// Verdicts reported by Oracle.
const (
	VerdictOK          Verdict = "ok"          // json.Marshal succeeds
	VerdictCycle       Verdict = "cycle"       // json.Marshal reports "encountered a cycle"
	VerdictUnsupported Verdict = "unsupported" // json.Marshal fails for another reason (NaN, func, chan, bad marshaler)
	VerdictPanic       Verdict = "panic"       // json.Marshal panicked (never expected)
)

// Oracle classifies v by what encoding/json does with it. It is the reference
// for "is this value cyclic" used across the test suite.
func Oracle(v any) (verdict Verdict) {
	defer func() {
		if recover() != nil {
			verdict = VerdictPanic
		}
	}()
	_, err := marshal(v)
	switch {
	case err == nil:
		return VerdictOK
	case strings.Contains(err.Error(), "encountered a cycle"):
		return VerdictCycle
	default:
		return VerdictUnsupported
	}
}

// Kind is one named hostile value.
type Kind struct {
	// Name is stable and unique: it is a test name and a golden file name.
	Name  string
	Group string
	// Heavy kinds cost real time or memory (5 MB bytes); entries opt in.
	Heavy bool
	// Cyclic: the value contains a reference cycle after wrappers are resolved
	// (Oracle(Resolved()) is VerdictCycle, or Oracle(Build()) when Resolved is nil).
	Cyclic bool
	// JSON is what Oracle returns for Build(); a wrapper may say VerdictOK
	// although it is cyclic when it has no MarshalJSON.
	JSON Verdict
	// Build returns a new value on every call.
	Build func() any
	// Resolved returns, for a wrapper kind, the plain value the wrapper
	// resolves to (the map its JSONSchema returns); nil for other kinds.
	Resolved func() any
	// Note is one line on what the kind is for (ledger rows, defect class).
	Note string
}

// Node is the struct used by pointer and struct kinds. It has exported fields
// of every container type, so a walker can reach a cycle through any of them.
type Node struct {
	Name string
	Next *Node
	Kids []any
	Meta map[string]any
}

// NamedString is a named string type (a key or a value).
type NamedString string

// Inner and Outer exercise exported and unexported embedded pointers.
type Inner struct {
	Label string
	Back  any
}

type inner struct {
	Label string
	Back  any
}

// OuterExported embeds an exported struct pointer.
type OuterExported struct {
	*Inner
	N int
}

// OuterUnexported embeds a pointer to an unexported struct type.
type OuterUnexported struct {
	*inner
	N int
}

// OuterValueEmbed embeds an unexported struct by value.
type OuterValueEmbed struct {
	inner
	N int
}

// HiddenCycle is a json.Marshaler whose output is whatever its held value
// marshals to: a cycle behind it is invisible to a reflection walk that stops
// at the marshaler, and json.Marshal reports it as an error.
type HiddenCycle struct{ V any }

// MarshalJSON implements json.Marshaler.
func (h HiddenCycle) MarshalJSON() ([]byte, error) {
	if err := cycleguard.CheckEncode(h.V); err != nil {
		return nil, err
	}
	return json.Marshal(h.V)
}

// PtrHiddenCycle is HiddenCycle with a pointer receiver.
type PtrHiddenCycle struct{ V any }

// MarshalJSON implements json.Marshaler.
func (h *PtrHiddenCycle) MarshalJSON() ([]byte, error) {
	if err := cycleguard.CheckEncode(h.V); err != nil {
		return nil, err
	}
	return json.Marshal(h.V)
}

// SelfPtr is a named pointer type that can point to itself.
type SelfPtr *SelfPtr

var (
	kindsMu    sync.Mutex
	extraKinds []Kind
)

// RegisterKinds adds kinds after the base list (for wrapper kinds that need
// other packages). Names must be unique and builders non-nil; it panics
// otherwise. Registering the same set twice is the caller's job to avoid
// (use sync.Once).
func RegisterKinds(ks ...Kind) {
	kindsMu.Lock()
	defer kindsMu.Unlock()
	seen := map[string]bool{}
	for _, k := range baseKinds {
		seen[k.Name] = true
	}
	for _, k := range extraKinds {
		seen[k.Name] = true
	}
	for _, k := range ks {
		if k.Name == "" || k.Build == nil || k.Group == "" || k.JSON == "" {
			panic(fmt.Sprintf("adversarial.RegisterKinds: kind %q needs Name, Group, JSON and Build", k.Name))
		}
		if seen[k.Name] {
			panic(fmt.Sprintf("adversarial.RegisterKinds: duplicate kind name %q", k.Name))
		}
		seen[k.Name] = true
		extraKinds = append(extraKinds, k)
	}
}

// AllKinds returns the base kinds followed by the registered ones.
func AllKinds() []Kind {
	kindsMu.Lock()
	defer kindsMu.Unlock()
	out := make([]Kind, 0, len(baseKinds)+len(extraKinds))
	out = append(out, baseKinds...)
	return append(out, extraKinds...)
}

// BaseKinds returns only the base list (stable order, used by Decode / Seed).
func BaseKinds() []Kind { return append([]Kind(nil), baseKinds...) }

// KindByName finds a kind in AllKinds.
func KindByName(name string) (Kind, bool) {
	for _, k := range AllKinds() {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// Cyclic builders. Each returns a new value.

func cycMap() map[string]any {
	m := map[string]any{"name": "x"}
	m["self"] = m
	return m
}

func cycMapTwoBranch() map[string]any {
	m := map[string]any{}
	m["a"] = m
	m["b"] = m
	return m
}

func cycSlice() []any {
	s := make([]any, 2)
	s[0] = "x"
	s[1] = s
	return s
}

// CyclicMap returns a map that holds itself.
func CyclicMap() map[string]any { return cycMap() }

// CyclicMapTwoBranch returns a map that holds itself twice (a walk bounded by
// depth alone visits 2^depth nodes).
func CyclicMapTwoBranch() map[string]any { return cycMapTwoBranch() }

// CyclicSlice returns a slice that holds itself.
func CyclicSlice() []any { return cycSlice() }

// OrdinarySchema is a realistic acyclic JSON Schema map with nested objects,
// arrays, enum, $ref into $defs and a default.
func OrdinarySchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "default": "x"},
			"tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "uniqueItems": true},
			"kind": map[string]any{"enum": []any{"a", "b"}},
			"item": map[string]any{"$ref": "#/$defs/item"},
		},
		"required": []any{"name"},
		"$defs": map[string]any{
			"item": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}}},
		},
	}
}

// RefLoopSchema is acyclic data whose $ref chain loops (not a Go cycle).
func RefLoopSchema() map[string]any {
	return map[string]any{
		"$ref": "#/$defs/a",
		"$defs": map[string]any{
			"a": map[string]any{"$ref": "#/$defs/b"},
			"b": map[string]any{"$ref": "#/$defs/a"},
		},
	}
}

// SchemaCycleKeys are the JSON Schema keywords a schema walker recurses
// through; CyclicSchema builds a schema that reaches itself through one.
var SchemaCycleKeys = []string{"properties", "items", "anyOf", "additionalProperties", "$defs"}

// CyclicSchema returns a JSON Schema map that contains itself through the
// keyword key (one of SchemaCycleKeys): a cycle a schema sanitizer actually
// walks, unlike an arbitrary "self" key.
func CyclicSchema(key string) map[string]any {
	m := map[string]any{}
	switch key {
	case "properties":
		m["type"] = "object"
		m["properties"] = map[string]any{"a": m}
	case "items":
		m["type"] = "array"
		m["items"] = m
	case "anyOf":
		m["anyOf"] = []any{m, map[string]any{"type": "string"}}
	case "additionalProperties":
		m["type"] = "object"
		m["additionalProperties"] = m
	case "$defs":
		m["$defs"] = map[string]any{"a": m}
		m["$ref"] = "#/$defs/a"
	default:
		panic("adversarial.CyclicSchema: unknown keyword " + key)
	}
	return m
}

func chainMap(n int) map[string]any {
	root := map[string]any{"leaf": 0}
	cur := root
	for i := 1; i < n; i++ {
		next := map[string]any{"leaf": i}
		cur["c"] = next
		cur = next
	}
	return root
}

func chainSlice(n int) []any {
	var v any = []any{n}
	for i := n - 1; i >= 1; i-- {
		v = []any{i, v}
	}
	return v.([]any)
}

func chainPtr(n int) *Node {
	root := &Node{Name: "root"}
	cur := root
	for i := 1; i < n; i++ {
		next := &Node{Name: "n"}
		cur.Next = next
		cur = next
	}
	return root
}

func ladder(k int) map[string]any {
	m := map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	return m
}

func selfPtr() SelfPtr {
	var p SelfPtr
	p = &p
	return p
}

func selfAnyPtr() *any {
	p := new(any)
	*p = p
	return p
}

func backNode() *Node {
	n := &Node{Name: "self"}
	n.Next = n
	return n
}

func twoNodes() *Node {
	a := &Node{Name: "a"}
	b := &Node{Name: "b", Next: a}
	a.Next = b
	return a
}

func nodeThroughMeta() *Node {
	n := &Node{Name: "n", Meta: map[string]any{}}
	n.Meta["me"] = n
	return n
}

func deepCycle() map[string]any {
	root := map[string]any{"name": "root"}
	cur := root
	for i := 0; i < 50; i++ {
		next := map[string]any{"i": i}
		cur["c"] = next
		cur = next
	}
	cur["back"] = root
	return root
}

func mutualMaps() map[string]any {
	a := map[string]any{"name": "a"}
	b := map[string]any{"name": "b", "a": a}
	a["b"] = b
	return a
}

func mapViaSlice() map[string]any {
	m := map[string]any{}
	m["s"] = []any{1, m}
	return m
}

func ordinaryObject() map[string]any {
	return map[string]any{
		"name":   "x",
		"count":  3,
		"ratio":  0.5,
		"ok":     true,
		"none":   nil,
		"list":   []any{1, "two", map[string]any{"three": 3}},
		"nested": map[string]any{"a": map[string]any{"b": []any{}}},
		"node":   &Node{Name: "n", Kids: []any{"k"}},
	}
}

func k(name, group string, cyclic bool, build func() any, note string) Kind {
	v := VerdictOK
	if cyclic {
		v = VerdictCycle
	}
	return Kind{Name: name, Group: group, Cyclic: cyclic, JSON: v, Build: build, Note: note}
}

// pastNestingLimit is kd for a value nested past the 10000 levels
// encoding/json encodes where it has a limit (see stdLimitsNesting): there
// json.Marshal reports an error for it, elsewhere it succeeds.
func pastNestingLimit(kd Kind) Kind {
	if stdLimitsNesting {
		kd.JSON = VerdictUnsupported
	}
	return kd
}

func unsupported(kd Kind) Kind { kd.JSON = VerdictUnsupported; return kd }
func heavy(kd Kind) Kind       { kd.Heavy = true; return kd }

// baseKinds is append-only: Decode and Seed index into it.
var baseKinds = []Kind{
	// 0..
	k("ordinary-object", GroupOrdinary, false, func() any { return ordinaryObject() }, "acyclic reference input for differentials"),
	k("ordinary-schema", GroupOrdinary, false, func() any { return OrdinarySchema() }, "acyclic JSON Schema with $ref and defaults"),
	k("cyclic-map", GroupMap, true, func() any { return cycMap() }, "L01 L26 L49 L50: map holding itself"),
	k("cyclic-slice", GroupSlice, true, func() any { return cycSlice() }, "slice holding itself"),
	k("cyclic-map-two-branch", GroupMap, true, func() any { return cycMapTwoBranch() }, "exponential for a depth-capped walk (L49 L52)"),
	k("cyclic-map-mutual", GroupMap, true, func() any { return mutualMaps() }, "a -> b -> a"),
	k("cyclic-map-via-slice", GroupMap, true, func() any { return mapViaSlice() }, "map -> slice -> map"),
	k("cyclic-map-deep", GroupMap, true, func() any { return deepCycle() }, "cycle closing 50 levels down"),
	k("cyclic-map-in-slice", GroupSlice, true, func() any { return []any{cycMap()} }, "cycle below the root"),
	k("cyclic-map-in-map", GroupMap, true, func() any { return map[string]any{"o": cycMap()} }, "cycle below the root"),
	k("self-pointer", GroupPointer, true, func() any { return selfAnyPtr() }, "L10: *any pointing at itself"),
	k("named-self-pointer", GroupPointer, true, func() any { return selfPtr() }, "L10: type P *P"),
	k("pointer-to-cyclic-map", GroupPointer, true, func() any { m := cycMap(); return &m }, "pointer to a cyclic map"),
	k("pointer-to-cyclic-slice", GroupPointer, true, func() any { s := cycSlice(); return &s }, "pointer to a cyclic slice"),
	k("struct-back-pointer", GroupStruct, true, func() any { return backNode() }, "L58-L60: pointer to struct with a back pointer"),
	k("struct-two-nodes", GroupStruct, true, func() any { return twoNodes() }, "a <-> b through pointers"),
	k("struct-cycle-through-meta", GroupStruct, true, func() any { return nodeThroughMeta() }, "struct field map holds the struct"),
	k("embedded-exported-ptr-cyclic", GroupStruct, true, func() any {
		o := &OuterExported{Inner: &Inner{Label: "i"}}
		o.Back = o
		return o
	}, "exported embedded pointer, back reference to the outer"),
	k("embedded-unexported-ptr-cyclic", GroupStruct, true, func() any {
		o := &OuterUnexported{inner: &inner{Label: "i"}}
		o.Back = o
		return o
	}, "unexported embedded pointer (read-only through reflect)"),
	k("embedded-unexported-value-cyclic", GroupStruct, true, func() any {
		o := &OuterValueEmbed{}
		o.Back = o
		return o
	}, "unexported embedded struct by value"),
	k("embedded-exported-ptr", GroupStruct, false, func() any { return &OuterExported{Inner: &Inner{Label: "i"}, N: 1} }, "L16 L60: ordinary embedded pointer"),
	k("embedded-unexported-ptr", GroupStruct, false, func() any { return &OuterUnexported{inner: &inner{Label: "i"}, N: 1} }, "ordinary unexported embedded pointer"),
	k("embedded-nil-ptr", GroupStruct, false, func() any { return &OuterExported{N: 1} }, "nil embedded pointer"),
	k("embedded-unexported-nil-ptr", GroupStruct, false, func() any { return &OuterUnexported{N: 1} }, "nil unexported embedded pointer"),
	k("struct-value", GroupStruct, false, func() any { return Node{Name: "v", Kids: []any{1}, Meta: map[string]any{"a": 1}} }, "struct by value, acyclic"),
	k("pointer-to-struct", GroupPointer, false, func() any { return &Node{Name: "p", Next: &Node{Name: "q"}} }, "L60: ordinary pointer (reflect.Value.Len on a pointer panics)"),
	k("pointer-to-pointer", GroupPointer, false, func() any { n := &Node{Name: "p"}; return &n }, "pointer to pointer"),
	k("pointer-to-map", GroupPointer, false, func() any { m := map[string]any{"a": 1}; return &m }, "L60: pointer to a map"),
	k("pointer-to-slice", GroupPointer, false, func() any { s := []any{1, 2}; return &s }, "L60: pointer to a slice"),
	k("pointer-in-map", GroupPointer, false, func() any { return map[string]any{"p": &Node{Name: "p"}} }, "L60: pointer nested in a caller map"),
	k("pointer-in-slice", GroupPointer, false, func() any { return []any{&Node{Name: "p"}} }, "pointer nested in a slice"),
	k("typed-nil-pointer", GroupTypedNil, false, func() any { return (*Node)(nil) }, "L16: typed nil pointer in an interface"),
	k("typed-nil-map", GroupTypedNil, false, func() any { return map[string]any(nil) }, "typed nil map"),
	k("typed-nil-slice", GroupTypedNil, false, func() any { return []any(nil) }, "typed nil slice"),
	k("typed-nil-in-map", GroupTypedNil, false, func() any {
		return map[string]any{"p": (*Node)(nil), "m": map[string]any(nil), "s": []any(nil), "i": nil}
	}, "L27 L44: typed nils nested in a map"),
	k("typed-nil-in-slice", GroupTypedNil, false, func() any { return []any{(*Node)(nil), map[string]any(nil), nil} }, "typed nils nested in a slice"),
	k("typed-nil-in-struct", GroupTypedNil, false, func() any { return &Node{Name: "n", Next: nil, Kids: nil, Meta: nil} }, "nil fields of a struct"),
	k("typed-nil-marshaler", GroupTypedNil, false, func() any { return (*PtrHiddenCycle)(nil) }, "typed nil pointer to a marshaler"),
	k("untyped-nil", GroupTypedNil, false, func() any { return nil }, "plain nil"),
	k("marshaler-hides-cycle", GroupMarshaler, true, func() any { return HiddenCycle{V: cycMap()} }, "L49 ACP: cycle behind MarshalJSON"),
	k("marshaler-ptr-hides-cycle", GroupMarshaler, true, func() any { return &PtrHiddenCycle{V: cycMap()} }, "pointer-receiver marshaler"),
	k("marshaler-in-slice-hides-cycle", GroupMarshaler, true, func() any { return []any{HiddenCycle{V: cycMap()}} }, "marshaler inside a slice"),
	k("marshaler-in-map-hides-cycle", GroupMarshaler, true, func() any { return map[string]any{"m": &PtrHiddenCycle{V: cycSlice()}} }, "marshaler inside a map"),
	k("marshaler-acyclic", GroupMarshaler, false, func() any { return HiddenCycle{V: map[string]any{"a": 1}} }, "marshaler with an ordinary value"),
	k("raw-message", GroupMarshaler, false, func() any { return json.RawMessage(`{"a":[1,2,{"b":null}]}`) }, "valid json.RawMessage"),
	unsupported(k("raw-message-invalid", GroupMarshaler, false, func() any { return json.RawMessage(`{`) }, "invalid json.RawMessage")),
	k("bytes-small", GroupBytes, false, func() any { return []byte("hello") }, "[]byte"),
	k("bytes-in-map", GroupBytes, false, func() any { return map[string]any{"b": []byte("hello")} }, "[]byte nested in a map"),
	heavy(k("bytes-5mb", GroupBytes, false, func() any { return make([]byte, 5<<20) }, "L56: 5 MB tool output")),
	heavy(k("float64-100k", GroupNumber, false, func() any { return make([]float64, 100000) }, "L56: scalar slice")),
	heavy(k("any-100k", GroupSlice, false, func() any { return make([]any, 100000) }, "100k nil elements")),
	k("wide-map-10k", GroupMap, false, func() any {
		m := make(map[string]any, 10000)
		for i := 0; i < 10000; i++ {
			m[fmt.Sprintf("k%05d", i)] = i
		}
		return m
	}, "L55 L57: wide map"),
	k("deep-chain-map-10k", GroupDeep, false, func() any { return chainMap(10000) }, "nesting at the guard cap"),
	k("deep-chain-slice-10k", GroupDeep, false, func() any { return chainSlice(10000) }, "slice nesting at the guard cap"),
	k("deep-chain-ptr-10k", GroupDeep, false, func() any { return chainPtr(10000) }, "pointer chain at the guard cap"),
	pastNestingLimit(k("deep-chain-map-20k", GroupDeep, false, func() any { return chainMap(20000) }, "nesting past the guard cap (error allowed, crash not)")),
	k("shared-pointer-twice", GroupShared, false, func() any { n := &Node{Name: "s"}; return []any{n, n} }, "same pointer twice: shared, not cyclic"),
	k("shared-map-twice", GroupShared, false, func() any { m := map[string]any{"a": 1}; return map[string]any{"x": m, "y": m} }, "same map twice"),
	k("shared-slice-twice", GroupShared, false, func() any { s := []any{1}; return []any{s, s} }, "same slice twice"),
	k("shared-sub-slice", GroupShared, false, func() any { s := []any{1, 2, 3}; return []any{s, s[:2]} }, "sub-slice shares the first element address with its parent"),
	k("shared-dag-ladder-14", GroupShared, false, func() any { return ladder(14) }, "2^14 paths through 15 nodes"),
	k("json-number", GroupNumber, false, func() any { return map[string]any{"n": json.Number("12.5")} }, "L12: json.Number"),
	unsupported(k("json-number-invalid", GroupNumber, false, func() any { return json.Number("abc") }, "invalid json.Number")),
	k("named-string", GroupNumber, false, func() any { return NamedString("x") }, "L12 L13: named string value"),
	k("named-string-map-key", GroupMap, false, func() any { return map[NamedString]any{"k": 1} }, "map with a named string key type"),
	k("map-int-key", GroupMap, false, func() any { return map[int]any{1: "a"} }, "map with an int key"),
	unsupported(k("nan", GroupNumber, false, func() any { return math.NaN() }, "NaN")),
	unsupported(k("nan-in-map", GroupNumber, false, func() any { return map[string]any{"x": math.NaN()} }, "NaN nested")),
	unsupported(k("func", GroupFunc, false, func() any { return func() {} }, "func value")),
	unsupported(k("func-in-map", GroupFunc, false, func() any { return map[string]any{"f": func() {}} }, "func nested")),
	unsupported(k("chan", GroupFunc, false, func() any { return make(chan int) }, "chan value")),
	k("ref-loop-schema", GroupRefLoop, false, func() any { return RefLoopSchema() }, "L49 ajv $ref hang: acyclic data, looping $ref"),
	k("ref-self-schema", GroupRefLoop, false, func() any { return map[string]any{"$ref": "#"} }, "$ref to the root"),
	// Schema-shaped cycles (appended: the walk follows these keywords, not an arbitrary key).
	k("cyclic-schema-properties", GroupMap, true, func() any { return CyclicSchema("properties") }, "L58 L59: cycle through properties"),
	k("cyclic-schema-items", GroupMap, true, func() any { return CyclicSchema("items") }, "cycle through items"),
	k("cyclic-schema-anyof", GroupMap, true, func() any { return CyclicSchema("anyOf") }, "cycle through anyOf"),
	k("cyclic-schema-additional-properties", GroupMap, true, func() any { return CyclicSchema("additionalProperties") }, "cycle through additionalProperties"),
	k("cyclic-schema-defs", GroupMap, true, func() any { return CyclicSchema("$defs") }, "cycle through $defs with a $ref to it"),
}

// ErrUnknownKind is returned when a kind name is not registered.
var ErrUnknownKind = errors.New("adversarial: unknown kind")
