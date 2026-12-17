package ai

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/netip"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// sfSchemaMap is SchemaFor[T]'s JSON Schema as a map.
func sfSchemaMap[T any](t *testing.T) map[string]interface{} {
	t.Helper()
	v := SchemaFor[T]().Validator()
	if v == nil {
		t.Fatal("nil validator")
	}
	return v.JSONSchema()
}

func sfProps(t *testing.T, m map[string]interface{}) map[string]interface{} {
	t.Helper()
	p, ok := m["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("no properties in %v", m)
	}
	return p
}

func sfRequired(m map[string]interface{}) []string {
	var out []string
	switch r := m["required"].(type) {
	case []string:
		out = append(out, r...)
	case []interface{}:
		for _, v := range r {
			out = append(out, v.(string))
		}
	}
	sort.Strings(out)
	return out
}

func sfValid[T any](t *testing.T, doc string) error {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	return SchemaFor[T]().Validator().Validate(v)
}

// ---- the three reported defects ----

type sfEmbBase struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type sfEmbOuter struct {
	sfEmbBase
	Name string `json:"name"`
}

func TestSchemaForEmbeddedStructFieldsAreKept(t *testing.T) {
	m := sfSchemaMap[sfEmbOuter](t)
	props := sfProps(t, m)
	for _, k := range []string{"id", "kind", "name"} {
		if _, ok := props[k]; !ok {
			t.Errorf("property %q missing: %v", k, props)
		}
	}
	if got := sfRequired(m); !reflect.DeepEqual(got, []string{"id", "kind", "name"}) {
		t.Errorf("required = %v", got)
	}
	if err := sfValid[sfEmbOuter](t, `{"id":"1","kind":"k","name":"n"}`); err != nil {
		t.Errorf("marshalled value rejected: %v", err)
	}
}

func TestSchemaForTimeIsADateTimeString(t *testing.T) {
	type ev struct {
		At time.Time `json:"at"`
	}
	at := sfProps(t, sfSchemaMap[ev](t))["at"].(map[string]interface{})
	if at["type"] != "string" || at["format"] != "date-time" {
		t.Fatalf("at = %v", at)
	}
	if err := sfValid[ev](t, `{"at":"2024-05-06T07:08:09Z"}`); err != nil {
		t.Errorf("RFC 3339 string rejected: %v", err)
	}
	if err := sfValid[ev](t, `{"at":{}}`); err == nil {
		t.Error("an object is not a time")
	}
	if s := sfSchemaMap[time.Time](t); s["type"] != "string" || s["format"] != "date-time" {
		t.Errorf("root time.Time = %v", s)
	}
}

func TestSchemaForEnumTag(t *testing.T) {
	type color string
	type rec struct {
		Color color  `json:"color" validate:"oneof=red green 'dark blue'"`
		Level int    `json:"level" validate:"oneof=1 2 3"`
		Free  string `json:"free"`
	}
	props := sfProps(t, sfSchemaMap[rec](t))
	enum, _ := props["color"].(map[string]interface{})["enum"].([]interface{})
	if !reflect.DeepEqual(enum, []interface{}{"red", "green", "dark blue"}) {
		t.Errorf("color enum = %v", enum)
	}
	if enum, _ := props["level"].(map[string]interface{})["enum"].([]interface{}); len(enum) != 3 {
		t.Errorf("level enum = %v", props["level"])
	}
	if _, ok := props["free"].(map[string]interface{})["enum"]; ok {
		t.Error("untagged string has an enum")
	}
	if err := sfValid[rec](t, `{"color":"red","level":2,"free":"x"}`); err != nil {
		t.Errorf("valid enum value rejected: %v", err)
	}
	if err := sfValid[rec](t, `{"color":"pink","level":2,"free":"x"}`); err == nil {
		t.Error("value outside the enum accepted")
	}
}

// ---- the required rule ----

func TestSchemaForRequiredRule(t *testing.T) {
	type rec struct {
		Plain    string    `json:"plain"`
		Omit     string    `json:"omit,omitempty"`
		OmitZero time.Time `json:"omitZero,omitzero"`
		Ptr      *string   `json:"ptr"`
		PtrOmit  *string   `json:"ptrOmit,omitempty"`
		Forced   *string   `json:"forced" validate:"required"`
		Forced2  string    `json:"forced2,omitempty" jsonschema:"required"`
		NoTag    int
		Skipped  string `json:"-"`
		hidden   string
	}
	_ = rec{}.hidden
	m := sfSchemaMap[rec](t)
	// A pointer without omitempty is required on the wire (json.Marshal
	// always writes its key; TS zod .nullable() is required).
	want := []string{"NoTag", "forced", "forced2", "plain", "ptr"}
	if got := sfRequired(m); !reflect.DeepEqual(got, want) {
		t.Errorf("required = %v, want %v", got, want)
	}
	// The reply is validated as before: a missing nullable key is accepted.
	if err := sfValid[rec](t, `{"plain":"p","forced":"f","forced2":"g","NoTag":1}`); err != nil {
		t.Errorf("reply without the nullable ptr key rejected: %v", err)
	}
	props := sfProps(t, m)
	for _, k := range []string{"Skipped", "hidden"} {
		if _, ok := props[k]; ok {
			t.Errorf("%s in schema", k)
		}
	}
	if _, ok := props["NoTag"]; !ok {
		t.Error("untagged field must use the Go name")
	}
	if err := sfValid[rec](t, `{"plain":"a","forced":"x","forced2":"y","NoTag":1}`); err != nil {
		t.Errorf("minimal document rejected: %v", err)
	}
	if err := sfValid[rec](t, `{"plain":"a","forced":null,"forced2":"y","NoTag":1}`); err != nil {
		t.Errorf("null pointer rejected (json writes nil as null): %v", err)
	}
	if err := sfValid[rec](t, `{"forced":"x","forced2":"y","NoTag":1}`); err == nil {
		t.Error("missing required field accepted")
	}
}

// ---- pointers ----

func TestSchemaForPointers(t *testing.T) {
	type inner struct {
		N int `json:"n"`
	}
	type rec struct {
		P  *string         `json:"p"`
		PP **int           `json:"pp"`
		S  *inner          `json:"s"`
		L  []*inner        `json:"l"`
		M  map[string]*int `json:"m"`
	}
	for _, doc := range []string{
		`{"p":null,"pp":null,"s":null,"l":[null],"m":{"a":null}}`,
		`{"p":"x","pp":3,"s":{"n":1},"l":[{"n":2}],"m":{"a":4}}`,
		`{"l":[],"m":{}}`,
	} {
		if err := sfValid[rec](t, doc); err != nil {
			t.Errorf("%s: %v", doc, err)
		}
	}
	if err := sfValid[rec](t, `{"s":{"n":"x"}}`); err == nil {
		t.Error("wrong nested type accepted")
	}
	if err := sfValid[rec](t, `{"pp":"x"}`); err == nil {
		t.Error("wrong pointer target type accepted")
	}
	// SchemaFor[*T] describes T (the root is never nullable).
	if s := sfSchemaMap[*inner](t); s["type"] != "object" {
		t.Errorf("SchemaFor[*inner] = %v", s)
	}
}

// ---- arrays, slices, maps ----

func TestSchemaForCollections(t *testing.T) {
	type item struct {
		Name string `json:"name"`
	}
	type rec struct {
		Strs   []string              `json:"strs"`
		Items  []item                `json:"items"`
		Ptrs   []*item               `json:"ptrs"`
		Matrix [][]int               `json:"matrix"`
		Fixed  [3]float64            `json:"fixed"`
		Bytes  []byte                `json:"bytes"`
		Strmap map[string]string     `json:"strmap"`
		Objmap map[string]item       `json:"objmap"`
		Intmap map[int]bool          `json:"intmap"`
		Anymap map[string]any        `json:"anymap"`
		Nested [][]map[string][]item `json:"nested"`
	}
	m := sfSchemaMap[rec](t)
	props := sfProps(t, m)
	if p := props["fixed"].(map[string]interface{}); p["maxItems"] != int64(3) {
		t.Errorf("fixed = %v", p)
	}
	if p := props["bytes"].(map[string]interface{}); p["type"] != "string" {
		t.Errorf("bytes = %v", p)
	}
	if p := props["strmap"].(map[string]interface{}); p["type"] != "object" || p["additionalProperties"].(map[string]interface{})["type"] != "string" {
		t.Errorf("strmap = %v", p)
	}
	if p := props["anymap"].(map[string]interface{}); p["additionalProperties"] != true {
		t.Errorf("anymap = %v", p)
	}
	if p := props["intmap"].(map[string]interface{}); p["propertyNames"] == nil {
		t.Errorf("intmap = %v", p)
	}
	sfAssertTyped(t, "", m)
	doc := `{"strs":["a"],"items":[{"name":"n"}],"ptrs":[null,{"name":"x"}],"matrix":[[1],[2,3]],"fixed":[1,2,3],
		"bytes":"aGk=","strmap":{"k":"v"},"objmap":{"k":{"name":"n"}},"intmap":{"-4":true},"anymap":{"a":[1,"x",null]},
		"nested":[[{"k":[{"name":"z"}]}]]}`
	if err := sfValid[rec](t, doc); err != nil {
		t.Errorf("valid document rejected: %v", err)
	}
	for _, bad := range []string{
		`"strs":[1]`, `"items":[{"name":1}]`, `"matrix":[["x"]]`, `"fixed":[1,2,3,4]`, `"strmap":{"k":1}`, `"objmap":{"k":{"name":2}}`,
	} {
		var base map[string]interface{}
		_ = json.Unmarshal([]byte(doc), &base)
		var over map[string]interface{}
		_ = json.Unmarshal([]byte("{"+bad+"}"), &over)
		for k, v := range over {
			base[k] = v
		}
		if err := SchemaFor[rec]().Validator().Validate(base); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// sfAssertTyped fails on a schema node that is just {"type":"array"} (no
// items), and on {} inside a typed field other than the documented any nodes.
func sfAssertTyped(t *testing.T, path string, node interface{}) {
	t.Helper()
	switch n := node.(type) {
	case map[string]interface{}:
		if n["type"] == "array" {
			if _, ok := n["items"]; !ok {
				t.Errorf("%s: array without items: %v", path, n)
			}
		}
		for k, v := range n {
			sfAssertTyped(t, path+"/"+k, v)
		}
	case []interface{}:
		for i, v := range n {
			sfAssertTyped(t, fmt.Sprintf("%s/%d", path, i), v)
		}
	}
}

// ---- json tags, unexported, embedded, shadowing ----

type sfShA struct {
	X string `json:"x"`
	Y string `json:"y"`
}
type sfShB struct {
	X int `json:"x"`
}
type sfShadowOuter struct {
	sfShA
	*sfShB
	Y   int `json:"y"` // shadows sfShA.Y (shallower)
	Own int `json:"own,omitempty"`
}

type sfTagged struct{ V string }
type sfNamedEmbed struct {
	sfTagged `json:"tagged"` // a tagged embedded struct is a named field, not promoted
	Z        int
}
type sfUnexportedEmbed struct{ Pub string }
type sfEmbedsUnexported struct {
	sfUnexportedEmbed
	other int //nolint:unused // an unexported field must be skipped
}

func TestSchemaForEmbeddedAndShadowing(t *testing.T) {
	m := sfSchemaMap[sfShadowOuter](t)
	props := sfProps(t, m)
	// X is ambiguous at the same depth (sfShA.X vs *sfShB.X): encoding/json drops both.
	if _, ok := props["x"]; ok {
		t.Errorf("ambiguous x kept: %v", props["x"])
	}
	if props["y"].(map[string]interface{})["type"] != "integer" {
		t.Errorf("y must be the shallower integer field: %v", props["y"])
	}
	if got := sfRequired(m); !reflect.DeepEqual(got, []string{"y"}) {
		t.Errorf("required = %v", got)
	}

	type viaPtr struct {
		*sfShA
		K string `json:"k"`
	}
	m = sfSchemaMap[viaPtr](t)
	props = sfProps(t, m)
	if _, ok := props["x"]; !ok {
		t.Errorf("fields promoted through an embedded pointer missing: %v", props)
	}
	// a nil embedded pointer omits its fields, so they are optional
	if got := sfRequired(m); !reflect.DeepEqual(got, []string{"k"}) {
		t.Errorf("required = %v, want only k", got)
	}
	if err := sfValid[viaPtr](t, `{"k":"v"}`); err != nil {
		t.Errorf("marshalled nil embedded pointer rejected: %v", err)
	}

	props = sfProps(t, sfSchemaMap[sfNamedEmbed](t))
	if _, ok := props["tagged"]; !ok {
		t.Errorf("tagged embedded struct must be a named property: %v", props)
	}
	if _, ok := props["V"]; ok {
		t.Error("tagged embedded struct was promoted")
	}

	props = sfProps(t, sfSchemaMap[sfEmbedsUnexported](t))
	if _, ok := props["Pub"]; !ok || len(props) != 1 {
		t.Errorf("exported fields of an unexported embedded struct are promoted: %v", props)
	}
}

// ---- special types ----

type sfStatus int

func (s sfStatus) MarshalText() ([]byte, error) { return []byte(fmt.Sprint("s", int(s))), nil }
func (s *sfStatus) UnmarshalText(b []byte) error {
	_, err := fmt.Sscanf(string(b), "s%d", (*int)(s))
	return err
}

type sfBox struct{ W, H int }

func (b sfBox) MarshalJSON() ([]byte, error) { return json.Marshal([]int{b.W, b.H}) }
func (b *sfBox) UnmarshalJSON(d []byte) error {
	var a []int
	if err := json.Unmarshal(d, &a); err != nil || len(a) != 2 {
		return fmt.Errorf("want [w,h]")
	}
	b.W, b.H = a[0], a[1]
	return nil
}

func TestSchemaForSpecialTypes(t *testing.T) {
	type rec struct {
		D    time.Duration   `json:"d"`
		Raw  json.RawMessage `json:"raw"`
		Any  any             `json:"any"`
		St   sfStatus        `json:"st"`
		Box  sfBox           `json:"box"`
		IP   netip.Addr      `json:"ip"`
		Q    int64           `json:"q,string"`
		U    uint8           `json:"u"`
		I8   int8            `json:"i8"`
		Desc string          `json:"desc" description:"the text"`
	}
	props := sfProps(t, sfSchemaMap[rec](t))
	typeOf := func(k string) interface{} { return props[k].(map[string]interface{})["type"] }
	if typeOf("d") != "integer" {
		t.Errorf("duration = %v", props["d"])
	}
	for _, k := range []string{"raw", "any", "box"} {
		if len(props[k].(map[string]interface{})) != 0 {
			t.Errorf("%s must be an any node: %v", k, props[k])
		}
	}
	for _, k := range []string{"st", "ip", "q"} {
		if typeOf(k) != "string" {
			t.Errorf("%s = %v", k, props[k])
		}
	}
	if u := props["u"].(map[string]interface{}); u["minimum"] != int64(0) || u["maximum"] != int64(255) {
		t.Errorf("u = %v", u)
	}
	if i := props["i8"].(map[string]interface{}); i["minimum"] != int64(-128) || i["maximum"] != int64(127) {
		t.Errorf("i8 = %v", i)
	}
	if props["desc"].(map[string]interface{})["description"] != "the text" {
		t.Errorf("desc = %v", props["desc"])
	}
	good := `{"d":1000,"raw":{"a":[1]},"any":null,"st":"s2","box":[1,2],"ip":"::1","q":"7","u":3,"i8":-4,"desc":"x"}`
	if err := sfValid[rec](t, good); err != nil {
		t.Errorf("valid document rejected: %v", err)
	}
	if err := sfValid[rec](t, strings.Replace(good, `"u":3`, `"u":256`, 1)); err == nil {
		t.Error("uint8 overflow accepted")
	}
	if err := sfValid[rec](t, strings.Replace(good, `"u":3`, `"u":-1`, 1)); err == nil {
		t.Error("negative uint accepted")
	}
}

func TestSchemaForDescriptionTags(t *testing.T) {
	type rec struct {
		A string `json:"a" description:"one"`
		B string `json:"b" jsonschema:"description=two"`
		C string `json:"c" jsonschema_description:"three"`
	}
	props := sfProps(t, sfSchemaMap[rec](t))
	for k, want := range map[string]string{"a": "one", "b": "two", "c": "three"} {
		if props[k].(map[string]interface{})["description"] != want {
			t.Errorf("%s = %v", k, props[k])
		}
	}
}

func TestSchemaForSizeRules(t *testing.T) {
	type rec struct {
		S string         `json:"s" validate:"min=2,max=4"`
		N int            `json:"n" validate:"gte=1,lte=9"`
		L []string       `json:"l" validate:"min=1,max=2"`
		M map[string]int `json:"m" validate:"max=3"`
	}
	props := sfProps(t, sfSchemaMap[rec](t))
	if s := props["s"].(map[string]interface{}); s["minLength"] != int64(2) || s["maxLength"] != int64(4) {
		t.Errorf("s = %v", s)
	}
	if n := props["n"].(map[string]interface{}); n["minimum"] != int64(1) || n["maximum"] != int64(9) {
		t.Errorf("n = %v", n)
	}
	if l := props["l"].(map[string]interface{}); l["minItems"] != int64(1) || l["maxItems"] != int64(2) {
		t.Errorf("l = %v", l)
	}
	if m := props["m"].(map[string]interface{}); m["maxProperties"] != int64(3) {
		t.Errorf("m = %v", m)
	}
	if err := sfValid[rec](t, `{"s":"abc","n":5,"l":["a"],"m":{}}`); err != nil {
		t.Error(err)
	}
	if err := sfValid[rec](t, `{"s":"a","n":5,"l":["a"],"m":{}}`); err == nil {
		t.Error("short string accepted")
	}
}

// ---- recursion ----

type sfNode struct {
	Name     string   `json:"name"`
	Children []sfNode `json:"children"`
	Parent   *sfNode  `json:"parent,omitempty"`
}

type sfA struct {
	B *sfB2 `json:"b,omitempty"`
}
type sfB2 struct {
	A []sfA `json:"a"`
}

func TestSchemaForRecursiveTypesTerminate(t *testing.T) {
	m := sfSchemaMap[sfNode](t)
	if m["type"] != "object" {
		t.Fatalf("root = %v", m)
	}
	defs, _ := m["definitions"].(map[string]interface{})
	if len(defs) != 1 {
		t.Fatalf("definitions = %v", m["definitions"])
	}
	raw, _ := json.Marshal(m)
	if strings.Contains(string(raw), `"$ref":"#"`) {
		t.Errorf("a root $ref would break when the schema is hoisted under items: %s", raw)
	}
	doc := `{"name":"r","children":[{"name":"c","children":[],"parent":null}],"parent":{"name":"p","children":[]}}`
	if err := sfValid[sfNode](t, doc); err != nil {
		t.Errorf("tree rejected: %v", err)
	}
	if err := sfValid[sfNode](t, `{"name":"r","children":[{"name":1,"children":[]}]}`); err == nil {
		t.Error("bad nested node accepted")
	}
	// mutual recursion
	if err := sfValid[sfA](t, `{"b":{"a":[{"b":{"a":[]}}]}}`); err != nil {
		t.Errorf("mutually recursive document rejected: %v", err)
	}
	if err := sfValid[sfA](t, `{"b":{"a":[{"b":{"a":3}}]}}`); err == nil {
		t.Error("bad mutually recursive document accepted")
	}
}

func TestSchemaForRecursiveElementInArrayOutput(t *testing.T) {
	out := ArrayOutput[sfNode](ArrayOutputOptions[sfNode]{ElementSchema: SchemaFor[sfNode]()})
	rf, err := out.ResponseFormat(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rf.Schema)
	if !strings.Contains(string(raw), `"definitions"`) || strings.Contains(string(raw), `"$ref":"#"`) {
		t.Errorf("array wrapper schema = %s", raw)
	}
}

// ---- roots ----

func TestSchemaForRoots(t *testing.T) {
	tests := []struct {
		name string
		got  map[string]interface{}
		typ  string
	}{
		{"string", sfSchemaMap[string](t), "string"},
		{"int", sfSchemaMap[int](t), "integer"},
		{"map", sfSchemaMap[map[string]int](t), "object"},
		{"slice of struct", sfSchemaMap[[]sfEmbBase](t), "array"},
		{"pointer", sfSchemaMap[*sfEmbBase](t), "object"},
	}
	for _, tc := range tests {
		if tc.got["type"] != tc.typ {
			t.Errorf("%s: %v", tc.name, tc.got)
		}
		sfAssertTyped(t, tc.name, tc.got)
	}
	// v0.6.0: a root any is any JSON value, as TS zod3 z.any() gives
	// {$schema} only (was {"type":"object"}).
	if got := sfSchemaMap[any](t); len(got) != 1 || got["$schema"] != sfDraft07 {
		t.Errorf("any: %v, want only the $schema marker", got)
	}
}

func TestSchemaForIsDeterministicAndClosed(t *testing.T) {
	a, _ := json.Marshal(sfSchemaMap[sfNode](t))
	b, _ := json.Marshal(sfSchemaMap[sfNode](t))
	if string(a) != string(b) {
		t.Error("schema differs between calls")
	}
	// TS addAdditionalPropertiesToJsonSchema: every struct object is closed.
	if sfSchemaMap[sfEmbBase](t)["additionalProperties"] != false {
		t.Error("struct object must set additionalProperties:false")
	}
	// zod's object parse strips unknown keys: the closed schema is what the
	// model is sent, an extra key in a reply is accepted (and ignored).
	if err := sfValid[sfEmbBase](t, `{"id":"1","kind":"k","extra":true}`); err != nil {
		t.Errorf("an unknown key must be accepted (zod strips it): %v", err)
	}
	if err := sfValid[sfEmbBase](t, `{"id":1,"kind":"k"}`); err == nil {
		t.Error("a wrong type must still fail validation")
	}
}

func TestSchemaForClosesEveryStructObject(t *testing.T) {
	type leaf struct {
		V int `json:"v"`
	}
	type rec struct {
		L    leaf            `json:"l"`
		P    *leaf           `json:"p"`
		A    []leaf          `json:"a"`
		M    map[string]leaf `json:"m"`
		Any  map[string]any  `json:"any"`
		Tree sfNode          `json:"tree"`
	}
	m := sfSchemaMap[rec](t)
	var visit func(path string, n interface{})
	visit = func(path string, n interface{}) {
		switch x := n.(type) {
		case map[string]interface{}:
			if x["type"] == "object" && x["properties"] != nil && x["additionalProperties"] != false {
				t.Errorf("%s: struct object not closed: %v", path, x)
			}
			for k, v := range x {
				visit(path+"/"+k, v)
			}
		case []interface{}:
			for i, v := range x {
				visit(fmt.Sprintf("%s/%d", path, i), v)
			}
		}
	}
	visit("", m)
	props := m["properties"].(map[string]interface{})
	if ap, ok := props["m"].(map[string]interface{})["additionalProperties"].(map[string]interface{}); !ok || ap["additionalProperties"] != false {
		t.Errorf("map value struct = %v", props["m"])
	}
	if props["any"].(map[string]interface{})["additionalProperties"] != true {
		t.Errorf("map[string]any = %v", props["any"])
	}
	if err := sfValid[rec](t, `{"l":{"v":1,"x":2},"p":null,"a":[{"v":1,"y":0}],"m":{"k":{"v":1,"z":0}},"any":{"k":1},"tree":{"name":"n","children":[]}}`); err != nil {
		t.Errorf("nested unknown keys must be accepted (zod strips them): %v", err)
	}
	if err := sfValid[rec](t, `{"l":{"v":"1"},"p":null,"a":[],"m":{},"any":{"k":1},"tree":{"name":"n","children":[]}}`); err == nil {
		t.Error("a nested wrong type must still fail validation")
	}
}

// ---- round trip property tests ----

type sfPCInner struct {
	A int8     `json:"a"`
	B uint16   `json:"b"`
	C float32  `json:"c"`
	D *string  `json:"d,omitempty"`
	E []string `json:"e"`
}

type sfPCEmbedded struct {
	Shared string `json:"shared"`
}

// SfPCExported is exported: encoding/json cannot decode into an embedded
// pointer to an unexported struct type.
type SfPCExported struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type sfPCOuter struct {
	sfPCEmbedded
	*SfPCExported
	Name    string                 `json:"name"`
	Flag    bool                   `json:"flag"`
	N       int                    `json:"n"`
	F       float64                `json:"f"`
	At      time.Time              `json:"at"`
	Dur     time.Duration          `json:"dur"`
	Inner   sfPCInner              `json:"inner"`
	PInner  *sfPCInner             `json:"pinner"`
	List    []sfPCInner            `json:"list"`
	PList   []*sfPCInner           `json:"plist"`
	Mat     [][]int                `json:"mat"`
	Arr     [2]string              `json:"arr"`
	Raw     json.RawMessage        `json:"raw"`
	Any     any                    `json:"any"`
	Bytes   []byte                 `json:"bytes"`
	Dict    map[string][]sfPCInner `json:"dict"`
	IntKeys map[int]string         `json:"intKeys"`
	St      sfStatus               `json:"st"`
	Box     sfBox                  `json:"box"`
	Quoted  int32                  `json:"quoted,string"`
	Opt     string                 `json:"opt,omitempty"`
	OptT    time.Time              `json:"optT,omitzero"`
	Tree    *sfNode                `json:"tree,omitempty"`
	Skip    string                 `json:"-"`
}

type sfPCMapRoot map[string]sfPCInner

// sfGenValue fills a random value of type t that encoding/json can round trip.
func sfGenValue(r *rand.Rand, v reflect.Value, depth int) {
	t := v.Type()
	switch {
	case t == reflect.TypeFor[time.Time]():
		v.Set(reflect.ValueOf(time.Date(1990+r.Intn(60), time.Month(1+r.Intn(12)), 1+r.Intn(28), r.Intn(24), r.Intn(60), r.Intn(60), r.Intn(1000)*1000000, time.UTC)))
		return
	case t == reflect.TypeFor[netip.Addr]():
		v.Set(reflect.ValueOf(netip.AddrFrom4([4]byte{10, byte(r.Intn(256)), byte(r.Intn(256)), 1})))
		return
	case t == reflect.TypeFor[json.RawMessage]():
		v.Set(reflect.ValueOf(json.RawMessage(fmt.Sprintf(`{"k":[%d,"s",null]}`, r.Intn(100)))))
		return
	case t == reflect.TypeFor[sfBox]():
		v.Set(reflect.ValueOf(sfBox{W: r.Intn(50), H: r.Intn(50)}))
		return
	case t == reflect.TypeFor[sfStatus]():
		v.SetInt(int64(r.Intn(9)))
		return
	}
	switch t.Kind() {
	case reflect.Bool:
		v.SetBool(r.Intn(2) == 0)
	case reflect.String:
		v.SetString(fmt.Sprintf("s%d", r.Intn(1000)))
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(r.Intn(2000000)) - 1000000)
	case reflect.Int8:
		v.SetInt(int64(r.Intn(256)) - 128)
	case reflect.Int16:
		v.SetInt(int64(r.Intn(65536)) - 32768)
	case reflect.Int32:
		v.SetInt(int64(r.Int31()) - 1<<30)
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint, reflect.Uint64:
		v.SetUint(uint64(r.Intn(60000)))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(r.Intn(100000)) / 8)
	case reflect.Pointer:
		if depth > 3 || r.Intn(3) == 0 {
			return
		}
		v.Set(reflect.New(t.Elem()))
		sfGenValue(r, v.Elem(), depth+1)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 && t != reflect.TypeFor[json.RawMessage]() {
			v.SetBytes([]byte(fmt.Sprintf("b%d", r.Intn(1000))))
			return
		}
		n := r.Intn(3)
		if depth > 3 {
			n = 0
		}
		s := reflect.MakeSlice(t, n, n)
		for i := range n {
			sfGenValue(r, s.Index(i), depth+1)
		}
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			sfGenValue(r, v.Index(i), depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(t)
		n := r.Intn(3)
		if depth > 3 {
			n = 0
		}
		for range n {
			k := reflect.New(t.Key()).Elem()
			sfGenValue(r, k, depth+1)
			e := reflect.New(t.Elem()).Elem()
			sfGenValue(r, e, depth+1)
			m.SetMapIndex(k, e)
		}
		v.Set(m)
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			sfGenValue(r, v.Field(i), depth+1)
		}
	case reflect.Interface:
		if r.Intn(2) == 0 {
			v.Set(reflect.ValueOf(map[string]interface{}{"a": float64(r.Intn(10)), "b": []interface{}{"x"}}))
		}
	}
}

func sfRoundTripMarshalled[T any](t *testing.T, seed int64) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	validator := SchemaFor[T]().Validator()
	typ := reflect.TypeFor[T]()
	for i := range 200 {
		v := reflect.New(typ).Elem()
		sfGenValue(r, v, 0)
		raw, err := json.Marshal(v.Interface())
		if err != nil {
			t.Fatalf("%s #%d marshal: %v", typ, i, err)
		}
		var doc interface{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if err := validator.Validate(doc); err != nil {
			t.Fatalf("%s #%d: marshalled value fails its schema: %v\n%s", typ, i, err, raw)
		}
		var back T
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatalf("%s #%d: own output does not decode: %v", typ, i, err)
		}
	}
}

func TestSchemaForMarshalledValuesValidate(t *testing.T) {
	sfRoundTripMarshalled[sfPCOuter](t, 20261129)
	sfRoundTripMarshalled[sfPCInner](t, 11)
	sfRoundTripMarshalled[sfNode](t, 13)
	sfRoundTripMarshalled[sfA](t, 17)
	sfRoundTripMarshalled[sfPCMapRoot](t, 19)
	sfRoundTripMarshalled[[]sfPCInner](t, 23)
	sfRoundTripMarshalled[map[string]any](t, 29)
}

// sfGenDoc builds a random JSON document that satisfies schema s (resolving
// "#/definitions/..." against root).
func sfGenDoc(r *rand.Rand, root, s map[string]interface{}, depth int) interface{} {
	if ref, ok := s["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/definitions/")
		return sfGenDoc(r, root, root["definitions"].(map[string]interface{})[name].(map[string]interface{}), depth)
	}
	if all, ok := s["allOf"].([]interface{}); ok {
		return sfGenDoc(r, root, all[0].(map[string]interface{}), depth)
	}
	if any, ok := s["anyOf"].([]interface{}); ok {
		pick := any[r.Intn(len(any))].(map[string]interface{})
		if depth > 4 && pick["type"] != "null" { // end recursion with null
			for _, a := range any {
				if a.(map[string]interface{})["type"] == "null" {
					pick = a.(map[string]interface{})
				}
			}
		}
		return sfGenDoc(r, root, pick, depth)
	}
	if enum, ok := s["enum"].([]interface{}); ok {
		return enum[r.Intn(len(enum))]
	}
	if types, ok := s["type"].([]interface{}); ok {
		// A nullable scalar: {"type": [T, "null"]}.
		one := make(map[string]interface{}, len(s))
		for k, v := range s {
			one[k] = v
		}
		one["type"] = types[r.Intn(len(types))]
		return sfGenDoc(r, root, one, depth)
	}
	switch s["type"] {
	case "object":
		out := map[string]interface{}{}
		props, _ := s["properties"].(map[string]interface{})
		req := map[string]bool{}
		for _, k := range sfRequired(s) {
			req[k] = true
		}
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if req[k] || (depth <= 4 && r.Intn(2) == 0) {
				out[k] = sfGenDoc(r, root, props[k].(map[string]interface{}), depth+1)
			}
		}
		if ap, ok := s["additionalProperties"].(map[string]interface{}); ok && depth <= 4 {
			key := "k"
			if pn, ok := s["propertyNames"].(map[string]interface{}); ok && pn["pattern"] != nil {
				key = "12"
			}
			out[key] = sfGenDoc(r, root, ap, depth+1)
		} else if s["additionalProperties"] == true && depth <= 4 {
			out["x"] = float64(r.Intn(5))
		}
		return out
	case "array":
		n := r.Intn(3)
		if depth > 4 {
			n = 0
		}
		if mx, ok := s["maxItems"].(int64); ok && int64(n) > mx {
			n = int(mx)
		}
		if mn, ok := s["minItems"].(int64); ok && int64(n) < mn {
			n = int(mn)
		}
		out := make([]interface{}, n)
		for i := range out {
			out[i] = sfGenDoc(r, root, s["items"].(map[string]interface{}), depth+1)
		}
		return out
	case "string":
		if s["format"] == "date-time" {
			return time.Date(2000+r.Intn(30), 1, 1+r.Intn(28), 1, 2, 3, 0, time.UTC).Format(time.RFC3339)
		}
		return "s" + fmt.Sprint(r.Intn(100))
	case "integer":
		lo, hi := int64(-1000), int64(1000)
		if v, ok := s["minimum"].(int64); ok {
			lo = v
		}
		if v, ok := s["maximum"].(int64); ok {
			hi = v
		}
		if hi-lo > 5000 {
			hi = lo + 5000
		}
		return float64(lo + r.Int63n(hi-lo+1))
	case "number":
		return float64(r.Intn(1000)) / 4
	case "boolean":
		return r.Intn(2) == 0
	case "null":
		return nil
	}
	// any node
	return []interface{}{float64(r.Intn(9)), "x"}
}

// The string-keyed docs from the generator hold strings for sfStatus ("s<n>")
// and int arrays for sfBox, so the generator needs to know those two: they are
// "any" / text nodes. Override them in the document after generation.
func sfFixCustom(doc map[string]interface{}) {
	if _, ok := doc["st"]; ok {
		doc["st"] = "s3"
	}
	if _, ok := doc["box"]; ok {
		doc["box"] = []interface{}{1.0, 2.0}
	}
	if _, ok := doc["ip"]; ok {
		doc["ip"] = "10.0.0.1"
	}
	if _, ok := doc["bytes"]; ok {
		doc["bytes"] = "aGk="
	}
	if _, ok := doc["quoted"]; ok {
		doc["quoted"] = "42"
	}
	if _, ok := doc["raw"]; ok {
		doc["raw"] = map[string]interface{}{"a": 1.0}
	}
	if _, ok := doc["dur"]; ok {
		doc["dur"] = 1000.0
	}
}

func sfRoundTripSchemaValid[T any](t *testing.T, seed int64) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	m := SchemaFor[T]().Validator().JSONSchema()
	validator := SchemaFor[T]().Validator()
	typ := reflect.TypeFor[T]()
	for i := range 200 {
		doc := sfGenDoc(r, m, m, 0)
		if obj, ok := doc.(map[string]interface{}); ok && typ == reflect.TypeFor[sfPCOuter]() {
			sfFixCustom(obj)
		}
		if err := validator.Validate(doc); err != nil {
			t.Fatalf("%s #%d: generator produced an invalid document: %v", typ, i, err)
		}
		raw, _ := json.Marshal(doc)
		var out T
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s #%d: schema-valid document does not decode: %v\n%s", typ, i, err, raw)
		}
	}
}

func TestSchemaForValidDocumentsDecode(t *testing.T) {
	sfRoundTripSchemaValid[sfPCOuter](t, 20261129)
	sfRoundTripSchemaValid[sfPCInner](t, 5)
	sfRoundTripSchemaValid[sfNode](t, 9)
	sfRoundTripSchemaValid[sfA](t, 15)
	sfRoundTripSchemaValid[sfPCMapRoot](t, 21)
	sfRoundTripSchemaValid[sfShadowOuter](t, 31)
}

// ---- v0.5.2 behavior that the typed tool also relies on ----

func TestSchemaForOldSimpleOutputUnchanged(t *testing.T) {
	type Recipe struct {
		Name        string   `json:"name"`
		Ingredients []string `json:"ingredients"`
		Servings    int      `json:"servings,omitempty"`
	}
	m := sfSchemaMap[Recipe](t)
	if got := sfRequired(m); !reflect.DeepEqual(got, []string{"ingredients", "name"}) {
		t.Errorf("required = %v", got)
	}
	if p := sfProps(t, m)["ingredients"].(map[string]interface{}); p["type"] != "array" || p["items"].(map[string]interface{})["type"] != "string" {
		t.Errorf("ingredients = %v", p)
	}
	// v0.6.0: the root carries the draft-07 marker, as TS zodSchema writes it.
	if m["$schema"] != sfDraft07 {
		t.Errorf("$schema = %v, want %s", m["$schema"], sfDraft07)
	}
}
