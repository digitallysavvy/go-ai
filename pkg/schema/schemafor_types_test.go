package schema_test

// W13: the SchemaFor type table.
//
// Property under test, for every Go type T in the table below and for every
// composition of T the generator builds (pointer, slice, array, map, struct
// field, optional pointer field, slice of pointers):
//
//  1. ai.SchemaFor[T]() returns without panic, overflow or hang;
//  2. json.Marshal of that schema is a JSON object, not "{}" unless T is any
//     JSON value, with the wanted root "type";
//  3. every value encoding/json emits for T (the samples) validates against it,
//     on the float64 decode path and on the json.Number decode path;
//  4. the document decodes back into T and re-marshals to the same bytes (the
//     schema does not describe a type the value cannot round trip through);
//  5. a JSON value of another type is rejected;
//  6. every object with "properties" is closed (additionalProperties false) in
//     the schema the model is sent, and every "$ref" names an entry of the root
//     "definitions";
//  7. json.Marshal(schema) is the schema the validator reports (the model is
//     sent what the validator describes).
//
// A failure names the type, the composition and the sample. To reproduce:
//
//	go test ./pkg/schema -run 'TestSchemaForTypeTable/<row>' -v
//
// An unbounded recursion on a recursive type is a fatal stack overflow (the
// Go runtime kills the test binary; the trace names the SchemaFor frames and
// this file's row). Run with -v: the last "=== RUN TestSchemaForTypeTable/<row>"
// line before the "fatal error" names the type.
//
// To add a type: add a sfCase[T](...) line to sfTypeRows. TestSchemaForTypeTableCoversKinds
// fails when a reflect.Kind has no row, and says which line to add.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Wanted root "type" values. sfAny is a schema with no type (any JSON value).
const (
	sfAny     = "any"
	sfString  = "string"
	sfInteger = "integer"
	sfNumber  = "number"
	sfBool    = "boolean"
	sfArray   = "array"
	sfObject  = "object"
)

// sfRow is one named type of the table.
type sfRow struct {
	name string
	// kinds are the reflect kinds the row exercises (for the coverage check).
	kinds []reflect.Kind
	run   func(t *testing.T)
}

// sfOpts tunes one row.
type sfOpts struct {
	// noVariants skips the generated compositions (types that already are one).
	noVariants bool
	// noRoundTrip skips the decode-back check (types encoding/json cannot decode).
	noRoundTrip bool
	// sliceType is the wanted root type of []T when it is not "array" ([]uint8
	// is a string, as encoding/json writes []byte).
	sliceType string
}

// sfCase builds the row of type T: the wanted root type and values encoding/json
// emits for T (non-nil slices and maps, as the documented Limits require).
func sfCase[T any](name, wantType string, opts sfOpts, samples ...T) sfRow {
	return sfRow{
		name:  name,
		kinds: []reflect.Kind{reflect.TypeFor[T]().Kind()},
		run: func(t *testing.T) {
			t.Helper()
			sfCheckType(t, name, wantType, opts, samples)
			if opts.noVariants {
				return
			}
			sfVariants(t, name, wantType, opts, samples)
		},
	}
}

// sfVariants is the type generator: it derives compositions of T at compile
// time (reflect cannot instantiate a generic function) and runs the same
// checks on each.
func sfVariants[T any](t *testing.T, name, wantType string, opts sfOpts, samples []T) {
	t.Helper()
	if len(samples) == 0 {
		return
	}
	s := samples[0]
	ptr := func(v T) *T { return &v }
	o := sfOpts{noVariants: true, noRoundTrip: opts.noRoundTrip}

	type field struct {
		F T `json:"f"`
	}
	type optPtr struct {
		F *T `json:"f,omitempty"`
	}
	type ptrField struct {
		F *T `json:"f"`
	}
	type ptrSlice struct {
		F []*T `json:"f"`
	}
	type nested struct {
		In field `json:"in"`
	}
	t.Run("ptr", func(t *testing.T) { sfCheckType(t, "*"+name, wantType, o, []*T{ptr(s)}) })
	sliceType := sfArray
	if opts.sliceType != "" {
		sliceType = opts.sliceType
	}
	t.Run("slice", func(t *testing.T) { sfCheckType(t, "[]"+name, sliceType, o, [][]T{{s}, {s, s}, {}}) })
	t.Run("array", func(t *testing.T) { sfCheckType(t, "[2]"+name, sfArray, o, [][2]T{{s, s}}) })
	t.Run("map", func(t *testing.T) { sfCheckType(t, "map[string]"+name, sfObject, o, []map[string]T{{"k": s}, {}}) })
	t.Run("field", func(t *testing.T) { sfCheckType(t, "struct{"+name+"}", sfObject, o, []field{{F: s}}) })
	t.Run("nested", func(t *testing.T) {
		sfCheckType(t, "struct{struct{"+name+"}}", sfObject, o, []nested{{In: field{F: s}}})
	})
	t.Run("ptrfield", func(t *testing.T) {
		sfCheckType(t, "struct{*"+name+"}", sfObject, o, []ptrField{{F: ptr(s)}, {F: nil}})
	})
	t.Run("optptr", func(t *testing.T) {
		sfCheckType(t, "struct{*"+name+",omitempty}", sfObject, o, []optPtr{{F: ptr(s)}, {}})
	})
	t.Run("ptrslice", func(t *testing.T) {
		sfCheckType(t, "struct{[]*"+name+"}", sfObject, o, []ptrSlice{{F: []*T{ptr(s), nil}}, {F: []*T{}}})
	})
}

// sfRejects is a JSON value of a different type than the wanted root.
func sfRejects(wantType string) (interface{}, bool) {
	switch wantType {
	case sfString:
		return float64(1), true
	case sfInteger, sfNumber, sfBool, sfArray, sfObject:
		return "x", true
	}
	return nil, false
}

// sfCheckType runs checks 1 to 7 on SchemaFor[T].
func sfCheckType[T any](t *testing.T, name, wantType string, opts sfOpts, samples []T) {
	t.Helper()
	where := fmt.Sprintf("SchemaFor[%s] (%T)", name, *new(T))
	if len(samples) == 0 {
		// The value checks below run once per sample: a row without any
		// would pass without checking a single value.
		t.Fatalf("%s: the row has no sample values", where)
	}

	s := ai.SchemaFor[T]()
	if s == nil || s.Validator() == nil {
		t.Fatalf("%s returned a nil schema or validator", where)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("%s: json.Marshal(schema): %v", where, err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%s: schema is not a JSON object: %s", where, data)
	}
	if wantType == sfAny {
		if _, has := doc["type"]; has && len(doc) > 0 && doc["type"] != nil {
			t.Errorf("%s: wanted a schema with no type (any JSON value), got %s", where, data)
		}
	} else {
		if len(doc) == 0 {
			t.Fatalf("%s: schema marshals as an empty object (the model is sent {}): want type %q", where, wantType)
		}
		if got, _ := doc["type"].(string); got != wantType {
			t.Errorf("%s: root type = %v, want %q: %s", where, doc["type"], wantType, data)
		}
	}

	// 7: the marshaled schema is the one the validator reports.
	want, err := json.Marshal(s.Validator().JSONSchema())
	if err != nil {
		t.Fatalf("%s: marshal Validator().JSONSchema(): %v", where, err)
	}
	if !sfSameJSON(data, want) {
		t.Errorf("%s: json.Marshal(schema) differs from Validator().JSONSchema():\n  marshal:   %s\n  validator: %s", where, data, want)
	}

	// 6: closed objects and resolvable refs.
	sfCheckStructure(t, where, doc)

	// 3 and 4: the values encoding/json emits.
	for i, v := range samples {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s sample %d: encoding/json cannot marshal the sample (fix the sample): %v", where, i, err)
		}
		for _, useNumber := range []bool{false, true} {
			dec := json.NewDecoder(bytes.NewReader(raw))
			if useNumber {
				dec.UseNumber()
			}
			var decoded interface{}
			if err := dec.Decode(&decoded); err != nil {
				t.Fatalf("%s sample %d: %v", where, i, err)
			}
			if err := s.Validator().Validate(decoded); err != nil {
				t.Errorf("%s: sample %d %s does not validate (json.Number decode: %v): %v", where, i, raw, useNumber, err)
			}
		}
		if !opts.noRoundTrip {
			var back T
			if err := json.Unmarshal(raw, &back); err != nil {
				t.Errorf("%s sample %d: %s does not decode back into the type: %v", where, i, raw, err)
				continue
			}
			again, err := json.Marshal(back)
			if err != nil || !bytes.Equal(again, raw) {
				t.Errorf("%s sample %d: round trip %s -> %s (%v)", where, i, raw, again, err)
			}
		}
	}

	// 5: another JSON type is rejected.
	if bad, ok := sfRejects(wantType); ok {
		if err := s.Validator().Validate(bad); err == nil {
			t.Errorf("%s: %v (wrong JSON type for a %s) validates", where, bad, wantType)
		}
	}
}

// sfSameJSON compares two JSON documents by value.
func sfSameJSON(a, b []byte) bool {
	var x, y interface{}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// sfCheckStructure walks the schema document: every object with "properties"
// is closed, every "$ref" is "#/definitions/<name>" and the name exists.
func sfCheckStructure(t *testing.T, where string, root map[string]interface{}) {
	t.Helper()
	defs, _ := root["definitions"].(map[string]interface{})
	var walk func(path string, v interface{})
	walk = func(path string, v interface{}) {
		switch n := v.(type) {
		case map[string]interface{}:
			if _, has := n["properties"]; has {
				if n["additionalProperties"] != false {
					t.Errorf("%s: object at %s has properties but is not closed (additionalProperties = %v)", where, path, n["additionalProperties"])
				}
			}
			if ref, ok := n["$ref"].(string); ok {
				name, found := strings.CutPrefix(ref, "#/definitions/")
				if !found {
					t.Errorf("%s: $ref %q at %s is not #/definitions/<name>", where, ref, path)
				} else if _, ok := defs[name]; !ok {
					t.Errorf("%s: $ref %q at %s has no definitions entry", where, ref, path)
				}
			}
			keys := make([]string, 0, len(n))
			for k := range n {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(path+"/"+k, n[k])
			}
		case []interface{}:
			for i, e := range n {
				walk(fmt.Sprintf("%s/%d", path, i), e)
			}
		}
	}
	walk("#", root)
}

// ---- the types ----

type (
	sfStr   string
	sfInt32 int32
	sfFlt   float64
	sfBoolT bool
	sfBytes []byte
	sfList  []string
	sfDict  map[string]int
	sfIDs   map[int]string
	sfAddrs map[netip.Addr]int
)

// sfFlex decodes itself (UnmarshalJSON) and encodes itself (MarshalJSON) as a
// string: any JSON value by the schema rules.
type sfFlex struct{ raw string }

func (f sfFlex) MarshalJSON() ([]byte, error) { return json.Marshal("flex:" + f.raw) }
func (f *sfFlex) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	f.raw = strings.TrimPrefix(s, "flex:")
	return nil
}

// sfText encodes itself as a JSON string through TextMarshaler.
type sfText struct{ a, b int }

func (x sfText) MarshalText() ([]byte, error) { return []byte(fmt.Sprintf("%d-%d", x.a, x.b)), nil }
func (x *sfText) UnmarshalText(b []byte) error {
	_, err := fmt.Sscanf(string(b), "%d-%d", &x.a, &x.b)
	return err
}

// sfBase is an unexported embedded type: its exported fields are promoted.
type sfBase struct {
	ID  int    `json:"id"`
	Tag string `json:"tag,omitempty"`
}

// SfPub is an exported embedded type.
type SfPub struct {
	Pub string `json:"pub"`
}

type sfEmbedVal struct {
	sfBase
	Name string `json:"name"`
}

type sfEmbedPtr struct {
	*SfPub
	Name string `json:"name"`
}

type sfEmbedUnexportedPtr struct {
	*sfBase
	Name string `json:"name"`
}

type sfEmbedNamed struct {
	sfBase `json:"base"`
	Name   string `json:"name"`
}

// sfAmbigA and sfAmbigB both declare "X" (untagged: go vet rejects equal tags): encoding/json drops an ambiguous name.
type sfAmbigA struct {
	X int
	A int `json:"a"`
}
type sfAmbigB struct {
	X string
}
type sfAmbig struct {
	sfAmbigA
	sfAmbigB
}

type sfTags struct {
	Kind  string    `json:"kind" validate:"oneof=a b 'c d'" description:"the kind"`
	Count int       `json:"count" validate:"min=1,max=9"`
	Name  string    `json:"name,omitempty" validate:"min=2,max=5"`
	Items []string  `json:"items" validate:"min=1,max=3"`
	Must  *string   `json:"must" validate:"required"`
	Skip  string    `json:"-"`
	Quote int       `json:"quote,string"`
	Flag  bool      `json:"flag,string"`
	Bad   string    `json:"bad name!"`
	When  time.Time `json:"when,omitzero"`
}

// sfKitchen has one field per documented kind.
type sfKitchen struct {
	B     bool              `json:"b"`
	S     string            `json:"s"`
	I     int               `json:"i"`
	I8    int8              `json:"i8"`
	I16   int16             `json:"i16"`
	I32   int32             `json:"i32"`
	I64   int64             `json:"i64"`
	U     uint              `json:"u"`
	U8    uint8             `json:"u8"`
	U16   uint16            `json:"u16"`
	U32   uint32            `json:"u32"`
	U64   uint64            `json:"u64"`
	F32   float32           `json:"f32"`
	F64   float64           `json:"f64"`
	Num   json.Number       `json:"num"`
	T     time.Time         `json:"t"`
	D     time.Duration     `json:"d"`
	Bytes []byte            `json:"bytes"`
	Raw   json.RawMessage   `json:"raw"`
	Any   any               `json:"any"`
	Flex  sfFlex            `json:"flex"`
	Txt   sfText            `json:"txt"`
	Addr  netip.Addr        `json:"addr"`
	Strs  []string          `json:"strs"`
	Arr   [2]int            `json:"arr"`
	M     map[string]string `json:"m"`
	MI    map[int]bool      `json:"mi"`
	MA    map[string]any    `json:"ma"`
	PS    *string           `json:"ps"`
	PP    **int             `json:"pp"`
	PSl   []*string         `json:"psl"`
	PM    map[string]*int   `json:"pm"`
	Named sfStr             `json:"named"`
	Sub   struct {
		A int `json:"a"`
	} `json:"sub"`
	Opt  string    `json:"opt,omitempty"`
	OZ   time.Time `json:"oz,omitzero"`
	Anon any       `json:"anon,omitempty"`
}

// ---- recursive types ----

type (
	sfTree  []sfTree
	sfDoc   map[string]sfDoc
	sfArr   [2]*sfArr
	sfPtr   *sfPtr
	sfMapSl map[string][]sfMapSl
)

type sfNode struct {
	Kids []sfNode `json:"kids"`
	Next *sfNode  `json:"next"`
}

type sfMutA struct {
	B *sfMutB `json:"b"`
}
type sfMutB struct {
	A []sfMutA `json:"a"`
}

type sfHolder struct {
	Tree sfTree `json:"tree"`
	Doc  sfDoc  `json:"doc"`
	One  sfNode `json:"one"`
	Two  sfNode `json:"two"`
}

func sfStrp(s string) *string { return &s }
func sfIntp(i int) *int       { return &i }

// sfTypeRows is the table. One line per type; sfCase[T](name, wantRootType, options, samples...).
func sfTypeRows() []sfRow {
	rows := []sfRow{
		// scalars
		sfCase("bool", sfBool, sfOpts{}, true, false),
		sfCase("string", sfString, sfOpts{}, "", "a", "héllo \"quoted\"  "),
		sfCase("int", sfInteger, sfOpts{}, 0, -1, 1<<30),
		sfCase("int8", sfInteger, sfOpts{}, int8(-128), int8(127)),
		sfCase("int16", sfInteger, sfOpts{}, int16(-32768), int16(32767)),
		sfCase("int32", sfInteger, sfOpts{}, int32(-1<<31), int32(1<<31-1)),
		sfCase("int64", sfInteger, sfOpts{}, int64(0), int64(1<<53)),
		sfCase("uint", sfInteger, sfOpts{}, uint(0), uint(7)),
		sfCase("uint8", sfInteger, sfOpts{sliceType: sfString}, uint8(0), uint8(255)),
		sfCase("uint16", sfInteger, sfOpts{}, uint16(0), uint16(65535)),
		sfCase("uint32", sfInteger, sfOpts{}, uint32(0), uint32(1<<32-1)),
		sfCase("uint64", sfInteger, sfOpts{}, uint64(0), uint64(1<<53)),
		sfCase("float32", sfNumber, sfOpts{}, float32(0), float32(0.1), float32(-2.5e10)),
		sfCase("float64", sfNumber, sfOpts{}, 0.0, 0.1, -1e300, 12345.6789),
		sfCase("json.Number", sfNumber, sfOpts{}, json.Number("0"), json.Number("12.5"), json.Number("-3e2")),
		sfCase("time.Duration", sfInteger, sfOpts{}, time.Duration(0), 90*time.Second),
		// named scalar types
		sfCase("named string", sfString, sfOpts{}, sfStr(""), sfStr("x")),
		sfCase("named int32", sfInteger, sfOpts{}, sfInt32(-5)),
		sfCase("named float64", sfNumber, sfOpts{}, sfFlt(1.5)),
		sfCase("named bool", sfBool, sfOpts{}, sfBoolT(true)),
		// time, bytes, text, raw, any
		sfCase("time.Time", sfString, sfOpts{}, time.Time{}, time.Date(2026, 10, 27, 1, 2, 3, 4, time.UTC), time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))),
		sfCase("[]byte", sfString, sfOpts{noVariants: false}, []byte{}, []byte("hello"), []byte{0, 255, 128}),
		sfCase("named []byte", sfString, sfOpts{}, sfBytes("abc")),
		sfCase("netip.Addr", sfString, sfOpts{}, netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("::1")),
		sfCase("TextMarshaler struct", sfString, sfOpts{}, sfText{1, 2}),
		sfCase[any]("any (root is any value, TS z.any())", sfAny, sfOpts{}, map[string]any{"a": 1.0}, map[string]any{}, "s", 3.0),
		sfCase("json.RawMessage", sfAny, sfOpts{}, json.RawMessage(`{"a":[1,"x",null]}`), json.RawMessage(`"s"`), json.RawMessage(`3`)),
		sfCase("self-decoding struct (MarshalJSON/UnmarshalJSON)", sfAny, sfOpts{}, sfFlex{"a"}, sfFlex{}),
		// collections
		sfCase("[]string", sfArray, sfOpts{}, []string{}, []string{"a", "b"}),
		sfCase("named []string", sfArray, sfOpts{}, sfList{"a"}),
		sfCase("[3]int", sfArray, sfOpts{}, [3]int{1, 2, 3}),
		sfCase("[][]int", sfArray, sfOpts{}, [][]int{{1}, {}, {2, 3}}),
		sfCase("map[string]int", sfObject, sfOpts{}, map[string]int{"a": 1}, map[string]int{}),
		sfCase("named map[string]int", sfObject, sfOpts{}, sfDict{"a": 1}),
		sfCase("map[int]string", sfObject, sfOpts{}, map[int]string{1: "a", -2: "b"}),
		sfCase("named map[int]string", sfObject, sfOpts{}, sfIDs{3: "c"}),
		sfCase("map[netip.Addr]int (text-marshaler keys)", sfObject, sfOpts{}, map[netip.Addr]int{netip.MustParseAddr("1.2.3.4"): 1}),
		sfCase("named map[netip.Addr]int", sfObject, sfOpts{}, sfAddrs{netip.MustParseAddr("::2"): 2}),
		sfCase("map[string]any", sfObject, sfOpts{}, map[string]any{"a": 1.0, "b": []any{"x", nil}, "c": map[string]any{}}),
		sfCase("map[string][]string", sfObject, sfOpts{}, map[string][]string{"a": {"x"}}),
		sfCase("[]map[string]*int", sfArray, sfOpts{}, []map[string]*int{{"a": sfIntp(1), "b": nil}}),
		sfCase("[]any", sfArray, sfOpts{}, []any{1.0, "x", nil, map[string]any{"k": true}}),
		// structs
		sfCase("struct{}", sfObject, sfOpts{}, struct{}{}),
		sfCase("embedded value struct", sfObject, sfOpts{}, sfEmbedVal{sfBase{1, ""}, "n"}, sfEmbedVal{sfBase{2, "t"}, "m"}),
		sfCase("embedded exported pointer struct", sfObject, sfOpts{}, sfEmbedPtr{&SfPub{"p"}, "n"}),
		sfCase("embedded unexported pointer struct", sfObject, sfOpts{noRoundTrip: true}, sfEmbedUnexportedPtr{&sfBase{3, "x"}, "n"}),
		sfCase("embedded with a json name", sfObject, sfOpts{}, sfEmbedNamed{sfBase{1, "t"}, "n"}),
		sfCase("ambiguous embedded name", sfObject, sfOpts{}, sfAmbig{sfAmbigA{1, 2}, sfAmbigB{"s"}}),
		sfCase("tags", sfObject, sfOpts{noVariants: false}, sfTags{
			Kind: "c d", Count: 3, Name: "abc", Items: []string{"a"}, Must: sfStrp("m"), Quote: 7, Flag: true, Bad: "b",
		}),
		sfCase("kitchen sink", sfObject, sfOpts{}, sfKitchen{
			Num: "1", Bytes: []byte("x"), Raw: json.RawMessage(`null`), Strs: []string{}, M: map[string]string{}, MI: map[int]bool{},
			MA: map[string]any{}, PSl: []*string{nil}, PM: map[string]*int{}, T: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Addr: netip.MustParseAddr("1.1.1.1"), Txt: sfText{3, 4}, I8: -3, U64: 9, PS: sfStrp("p"),
		}),
		// recursive types: each overflowed the stack before the guard
		sfCase("recursive named slice (type Tree []Tree)", sfArray, sfOpts{}, sfTree{}, sfTree{{}, {{}, {}}}),
		sfCase("recursive named map (type Doc map[string]Doc)", sfObject, sfOpts{}, sfDoc{}, sfDoc{"a": {"b": {}}, "c": {}}),
		sfCase("recursive named array (type Arr [2]*Arr)", sfArray, sfOpts{noVariants: false}, sfArr{}, sfArr{{}, nil}),
		sfCase("recursive map of slices", sfObject, sfOpts{}, sfMapSl{"a": {{}, {"b": {}}}}),
		sfCase("recursive struct (Kids []Node, Next *Node)", sfObject, sfOpts{}, sfNode{Kids: []sfNode{}}, sfNode{Kids: []sfNode{{Kids: []sfNode{}}}, Next: &sfNode{Kids: []sfNode{}}}),
		sfCase("mutually recursive structs", sfObject, sfOpts{}, sfMutB{A: []sfMutA{{B: &sfMutB{A: []sfMutA{}}}, {}}}),
		sfCase("holder of several recursive types", sfObject, sfOpts{}, sfHolder{
			Tree: sfTree{{}}, Doc: sfDoc{"x": {}}, One: sfNode{Kids: []sfNode{}}, Two: sfNode{Kids: []sfNode{}, Next: &sfNode{Kids: []sfNode{}}},
		}),
	}
	return rows
}

func TestSchemaForTypeTable(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range sfTypeRows() {
		if seen[row.name] {
			t.Fatalf("duplicate row name %q in sfTypeRows", row.name)
		}
		seen[row.name] = true
		t.Run(row.name, row.run)
	}
}

// ---- documented per-field rules ----

type sfUnsupported struct {
	Ch  chan int        `json:"ch"`
	Fn  func()          `json:"fn"`
	C   complex128      `json:"c"`
	MF  map[float64]int `json:"mf"`
	MB  map[bool]int    `json:"mb"`
	Ptr sfPtr           `json:"ptr"`
	OK  int             `json:"ok"`
}

type sfBadTag struct {
	BadName string `json:"a\\b"` //nolint:staticcheck // an invalid tag name is the case under test
	Good    string `json:"good"`
}

// sfSchemaDoc returns json.Marshal(SchemaFor[T]()) decoded.
func sfSchemaDoc[T any](t *testing.T) map[string]interface{} {
	t.Helper()
	data, err := json.Marshal(ai.SchemaFor[T]())
	if err != nil {
		t.Fatalf("SchemaFor[%T]: %v", *new(T), err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("SchemaFor[%T] is not an object: %s", *new(T), data)
	}
	return doc
}

// sfWantProps checks the schema property by property against the documented
// rule; a message names the field and both documents.
func sfWantProps(t *testing.T, typeName string, doc map[string]interface{}, want map[string]string, wantRequired []string) {
	t.Helper()
	props, _ := doc["properties"].(map[string]interface{})
	for field, w := range want {
		got, ok := props[field]
		if !ok {
			t.Errorf("%s: property %q is missing; want %s", typeName, field, w)
			continue
		}
		gotJSON, _ := json.Marshal(got)
		if !sfSameJSON(gotJSON, []byte(w)) {
			t.Errorf("%s: property %q = %s, want %s", typeName, field, gotJSON, w)
		}
	}
	got, _ := doc["required"].([]interface{})
	var req []string
	for _, r := range got {
		req = append(req, fmt.Sprint(r))
	}
	if !reflect.DeepEqual(req, wantRequired) {
		t.Errorf("%s: required = %v, want %v", typeName, req, wantRequired)
	}
}

func TestSchemaForFieldRules(t *testing.T) {
	t.Run("kitchen sink", func(t *testing.T) {
		sfWantProps(t, "sfKitchen", sfSchemaDoc[sfKitchen](t), map[string]string{
			"i8":    `{"type":"integer","minimum":-128,"maximum":127}`,
			"i16":   `{"type":"integer","minimum":-32768,"maximum":32767}`,
			"i32":   `{"type":"integer","minimum":-2147483648,"maximum":2147483647}`,
			"i64":   `{"type":"integer"}`,
			"u":     `{"type":"integer","minimum":0}`,
			"u8":    `{"type":"integer","minimum":0,"maximum":255}`,
			"u16":   `{"type":"integer","minimum":0,"maximum":65535}`,
			"u32":   `{"type":"integer","minimum":0,"maximum":4294967295}`,
			"u64":   `{"type":"integer","minimum":0}`,
			"f32":   `{"type":"number"}`,
			"num":   `{"type":"number"}`,
			"t":     `{"type":"string","format":"date-time"}`,
			"oz":    `{"type":"string","format":"date-time"}`,
			"d":     `{"type":"integer"}`,
			"bytes": `{"type":"string"}`,
			"raw":   `{}`,
			"any":   `{}`,
			"flex":  `{}`,
			"txt":   `{"type":"string"}`,
			"addr":  `{"type":"string"}`,
			"arr":   `{"type":"array","items":{"type":"integer"},"maxItems":2}`,
			"m":     `{"type":"object","additionalProperties":{"type":"string"},"propertyNames":{"type":"string"}}`,
			"mi":    `{"type":"object","additionalProperties":{"type":"boolean"},"propertyNames":{"type":"string","pattern":"^-?[0-9]+$"}}`,
			"ma":    `{"type":"object","additionalProperties":true,"propertyNames":{"type":"string"}}`,
			"ps":    `{"type":["string","null"]}`,
			"pp":    `{"anyOf":[{"type":"integer"},{"type":"null"}]}`,
			"psl":   `{"type":"array","items":{"type":["string","null"]}}`,
			"pm":    `{"type":"object","additionalProperties":{"anyOf":[{"type":"integer"},{"type":"null"}]},"propertyNames":{"type":"string"}}`,
			"named": `{"type":"string"}`,
			"sub":   `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"integer"}},"required":["a"]}`,
		}, []string{"b", "s", "i", "i8", "i16", "i32", "i64", "u", "u8", "u16", "u32", "u64", "f32", "f64", "num", "t", "d",
			"bytes", "raw", "any", "flex", "txt", "addr", "strs", "arr", "m", "mi", "ma", "ps", "pp", "psl", "pm", "named", "sub"})
	})

	t.Run("validate and json tags", func(t *testing.T) {
		sfWantProps(t, "sfTags", sfSchemaDoc[sfTags](t), map[string]string{
			"kind":      `{"type":"string","enum":["a","b","c d"],"description":"the kind"}`,
			"count":     `{"type":"integer","minimum":1,"maximum":9}`,
			"name":      `{"type":"string","minLength":2,"maxLength":5}`,
			"items":     `{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":3}`,
			"must":      `{"type":["string","null"]}`,
			"quote":     `{"type":"string"}`,
			"flag":      `{"type":"string"}`,
			"when":      `{"type":"string","format":"date-time"}`,
			"bad name!": `{"type":"string"}`,
		}, []string{"kind", "count", "items", "must", "quote", "flag", "bad name!"})
		if _, has := sfSchemaDoc[sfTags](t)["properties"].(map[string]interface{})["Skip"]; has {
			t.Error("a json:\"-\" field is a property")
		}
	})

	t.Run("embedded fields are promoted", func(t *testing.T) {
		sfWantProps(t, "sfEmbedVal", sfSchemaDoc[sfEmbedVal](t), map[string]string{
			"id": `{"type":"integer"}`, "tag": `{"type":"string"}`, "name": `{"type":"string"}`,
		}, []string{"id", "name"})
		// promoted through an embedded pointer: optional.
		sfWantProps(t, "sfEmbedUnexportedPtr", sfSchemaDoc[sfEmbedUnexportedPtr](t), map[string]string{
			"id": `{"type":"integer"}`, "tag": `{"type":"string"}`, "name": `{"type":"string"}`,
		}, []string{"name"})
		// an ambiguous name is dropped.
		sfWantProps(t, "sfAmbig", sfSchemaDoc[sfAmbig](t), map[string]string{"a": `{"type":"integer"}`}, []string{"a"})
		if props := sfSchemaDoc[sfAmbig](t)["properties"].(map[string]interface{}); len(props) != 1 {
			t.Errorf("sfAmbig properties = %v, want only a", props)
		}
	})

	t.Run("kinds JSON cannot carry are left out", func(t *testing.T) {
		doc := sfSchemaDoc[sfUnsupported](t)
		sfWantProps(t, "sfUnsupported", doc, map[string]string{"ok": `{"type":"integer"}`}, []string{"ok"})
		if props := doc["properties"].(map[string]interface{}); len(props) != 1 {
			t.Errorf("sfUnsupported properties = %v, want only ok (chan, func, complex, map[float64], map[bool] and a self-pointer type are not properties)", props)
		}
	})

	t.Run("invalid json tag name falls back to the Go field name", func(t *testing.T) {
		props := sfSchemaDoc[sfBadTag](t)["properties"].(map[string]interface{})
		raw, _ := json.Marshal(sfBadTag{BadName: "x", Good: "y"})
		// The property is named as the running release's encoding/json
		// names the member: up to Go 1.26 the invalid name `a\b` is ignored
		// (the Go field name BadName); Go 1.27 reads the name up to the
		// backslash ("a").
		var members map[string]string
		if err := json.Unmarshal(raw, &members); err != nil || len(members) != 2 || members["good"] != "y" {
			t.Fatalf("encoding/json wrote %s (%v)", raw, err)
		}
		for name := range members {
			if _, has := props[name]; !has || len(props) != 2 {
				t.Errorf("sfBadTag properties = %v, want the members encoding/json writes (%s)", props, raw)
			}
		}
		var doc interface{}
		_ = json.Unmarshal(raw, &doc)
		if err := ai.SchemaFor[sfBadTag]().Validator().Validate(doc); err != nil {
			t.Errorf("value %s encoding/json emits does not validate: %v", raw, err)
		}
	})

	// Pinned: a pointer ROOT is described as its element type and is not
	// nullable (only pointer fields, elements and values are). v0.5.2 did the
	// same (RUN against a v0.5.2 checkout: SchemaFor[*string], [*struct]
	// and [**int] validate the element type and reject null, as here), so a nil root *T marshals null and fails validation, as a zod
	// non-nullable object does in TS. Not a regression.
	t.Run("nil root pointer is rejected (pinned, same as v0.5.2)", func(t *testing.T) {
		doc := sfSchemaDoc[*string](t)
		if doc["type"] != "string" {
			t.Errorf("SchemaFor[*string] = %v, want the element type {\"type\":\"string\"}", doc)
		}
		if err := ai.SchemaFor[*string]().Validator().Validate(nil); err == nil {
			t.Error("null validates against a pointer root: the root is documented as non-nullable (v0.5.2 parity); update this pin and the migration entry together")
		}
	})

	// v0.6.0: a root any is any JSON value, as TS zod3 z.any() (was
	// {"type":"object"}); a tool input root stays an object (sfSchemaOf).
	t.Run("root any is any value", func(t *testing.T) {
		doc := sfSchemaDoc[any](t)
		if len(doc) != 1 || doc["$schema"] != "http://json-schema.org/draft-07/schema#" {
			t.Errorf("SchemaFor[any] = %v, want only the draft-07 $schema marker", doc)
		}
		for _, v := range []interface{}{"x", 1.0, true, nil, []interface{}{}, map[string]interface{}{}} {
			if err := ai.SchemaFor[any]().Validator().Validate(v); err != nil {
				t.Errorf("SchemaFor[any] rejects %v: %v", v, err)
			}
		}
	})

	t.Run("self-referential pointer type terminates", func(t *testing.T) {
		// type P *P looped forever in sfDeref. A hang here is a test timeout.
		doc := sfSchemaDoc[sfPtr](t)
		if len(doc) == 0 {
			t.Errorf("SchemaFor[sfPtr] marshals as {}")
		}
	})
}

// TestSchemaForTypeTableCoversKinds fails when a reflect.Kind that
// encoding/json can carry has no row in sfTypeRows.
func TestSchemaForTypeTableCoversKinds(t *testing.T) {
	have := map[reflect.Kind]bool{}
	for _, r := range sfTypeRows() {
		for _, k := range r.kinds {
			have[k] = true
		}
	}
	for _, k := range []reflect.Kind{
		reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.String, reflect.Slice, reflect.Array, reflect.Map,
		reflect.Struct, reflect.Interface,
	} {
		if !have[k] {
			t.Errorf("reflect.Kind %v has no row in sfTypeRows (pkg/schema/schemafor_types_test.go): add sfCase[<a %v type>](name, wantRootType, sfOpts{}, samples...)", k, k)
		}
	}
	// A Kind that SchemaFor cannot describe and encoding/json cannot carry is
	// handled in TestSchemaForFieldRules.
}
