package ai

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"math/rand"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Round 102 checks of SchemaFor and the typed tools.

func r102schemaMap[T any](t *testing.T) map[string]interface{} {
	t.Helper()
	return SchemaFor[T]().Validator().JSONSchema()
}

func r102schemaDoc(t *testing.T, doc string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// roundTrip: the Go value marshals to a document the schema accepts, and that
// document decodes back to the same value.
func r102schemaRoundTrip[T any](t *testing.T, value T) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := SchemaFor[T]().Validator().Validate(r102schemaDoc(t, string(data))); err != nil {
		t.Fatalf("marshalled %s does not validate: %v", data, err)
	}
	var back T
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, value) {
		t.Fatalf("round trip: %v != %v", back, value)
	}
}

// ---- recursion through named slice, array, map and pointer types ----

type r102schemaTree []r102schemaTree
type r102schemaDoc2 map[string]r102schemaDoc2
type r102schemaArr [2]*r102schemaArr
type r102schemaPtr *r102schemaPtr
type r102schemaHolder struct {
	Tree r102schemaTree `json:"tree"`
	Doc  r102schemaDoc2 `json:"doc"`
}

// A named slice or map type that contains itself overflowed the stack (a fatal
// error, not a panic): SchemaFor must describe it with a definition and $ref.
func TestR102schemaRecursiveNamedCollections(t *testing.T) {
	for name, m := range map[string]map[string]interface{}{
		"slice":  r102schemaMap[r102schemaTree](t),
		"map":    r102schemaMap[r102schemaDoc2](t),
		"array":  r102schemaMap[r102schemaArr](t),
		"holder": r102schemaMap[r102schemaHolder](t),
	} {
		defs, _ := m["definitions"].(map[string]interface{})
		if len(defs) == 0 {
			t.Errorf("%s: no definitions: %v", name, m)
		}
	}
	r102schemaRoundTrip(t, r102schemaTree{{}, {{}, {}}})
	r102schemaRoundTrip(t, r102schemaDoc2{"a": {"b": {}}, "c": {}})
	r102schemaRoundTrip(t, r102schemaHolder{Tree: r102schemaTree{{}}, Doc: r102schemaDoc2{"x": {}}})
	if err := SchemaFor[r102schemaTree]().Validator().Validate(r102schemaDoc(t, `[[],["x"]]`)); err == nil {
		t.Error("a string inside the recursive slice must fail validation")
	}
	if err := SchemaFor[r102schemaDoc2]().Validator().Validate(r102schemaDoc(t, `{"a":{"b":1}}`)); err == nil {
		t.Error("a number inside the recursive map must fail validation")
	}
	// ArrayOutput hoists the definitions: the refs must still resolve.
	out := ArrayOutput[r102schemaHolder](ArrayOutputOptions[r102schemaHolder]{ElementSchema: SchemaFor[r102schemaHolder]()})
	got, err := out.ParseCompleteOutput(context.Background(), ParseCompleteOutputOptions{Text: `{"elements":[{"tree":[[]],"doc":{"a":{}}}]}`})
	if err != nil || len(got) != 1 || len(got[0].Tree) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := out.ParseCompleteOutput(context.Background(), ParseCompleteOutputOptions{Text: `{"elements":[{"tree":[["x"]],"doc":{}}]}`}); err == nil {
		t.Error("an invalid nested element must fail")
	}
}

// type P *P looped forever in sfDeref.
func TestR102schemaSelfPointerType(t *testing.T) {
	done := make(chan map[string]interface{}, 1)
	go func() { done <- r102schemaMap[r102schemaPtr](t) }()
	select {
	case m := <-done:
		if m["type"] != "object" {
			t.Errorf("schema = %v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SchemaFor of a self-referential pointer type did not return")
	}
	type holder struct {
		P r102schemaPtr `json:"p"`
		N int           `json:"n"`
	}
	props := sfProps(t, r102schemaMap[holder](t))
	if _, ok := props["p"]; ok {
		t.Errorf("a field JSON cannot carry must be left out: %v", props)
	}
	if _, ok := props["n"]; !ok {
		t.Errorf("n missing: %v", props)
	}
}

// ---- json.Number ----

func TestR102schemaJSONNumber(t *testing.T) {
	type rec struct {
		N json.Number            `json:"n"`
		M map[string]json.Number `json:"m"`
		P *json.Number           `json:"p,omitempty"`
		B json.Number            `json:"b" validate:"min=1,max=10"`
	}
	props := sfProps(t, r102schemaMap[rec](t))
	if n := props["n"].(map[string]interface{}); n["type"] != "number" {
		t.Errorf("n = %v", n)
	}
	if b := props["b"].(map[string]interface{}); b["minimum"] != int64(1) || b["maximum"] != int64(10) {
		t.Errorf("b = %v", b)
	}
	p := json.Number("5")
	r102schemaRoundTrip(t, rec{N: "12", M: map[string]json.Number{"a": "1.5"}, P: &p, B: "3"})
	if err := sfValid[rec](t, `{"n":"12","m":{},"b":3}`); err == nil {
		t.Error("a string for a json.Number must fail (encoding/json writes a number)")
	}
	// A typed tool takes the number the model sends.
	tool := MustNewTool("t", "", ttEcho[struct {
		N json.Number `json:"n"`
	}])
	got, err := ttRun(t, tool, map[string]interface{}{"n": 2.5})
	if err != nil || got.(struct {
		N json.Number `json:"n"`
	}).N != "2.5" {
		t.Fatalf("got %v, %v", got, err)
	}
}

// ---- maps encoding/json cannot carry ----

func TestR102schemaUnsupportedMapKeys(t *testing.T) {
	type rec struct {
		F map[float64]int `json:"f"`
		B map[bool]string `json:"b"`
		S map[string]int  `json:"s"`
	}
	props := sfProps(t, r102schemaMap[rec](t))
	if len(props) != 1 || props["s"] == nil {
		t.Errorf("only the string-keyed map is carried: %v", props)
	}
	if m := r102schemaMap[map[float64]int](t); m["type"] != "object" {
		t.Errorf("root = %v", m)
	}
}

// ---- rule parameters beyond the double-exact range ----

func TestR102schemaHugeRuleParameters(t *testing.T) {
	type rec struct {
		S string   `json:"s" validate:"min=1e30,max=1e300"`
		A []string `json:"a" validate:"max=99999999999999999999"`
	}
	props := sfProps(t, r102schemaMap[rec](t))
	s := props["s"].(map[string]interface{})
	if lo, _ := s["minLength"].(int64); lo <= 0 || lo > 1<<53 {
		t.Errorf("minLength = %v", s["minLength"])
	}
	if hi, _ := s["maxLength"].(int64); hi <= 0 || hi > 1<<53 {
		t.Errorf("maxLength = %v", s["maxLength"])
	}
	if hi, _ := props["a"].(map[string]interface{})["maxItems"].(int64); hi <= 0 {
		t.Errorf("maxItems = %v", props["a"])
	}
}

// ---- validation follows zod: unknown keys are stripped, not rejected ----

type r102schemaNamed struct {
	Name string `json:"name"`
	Opt  string `json:"opt,omitempty"`
	Skip string `json:"-"`
}

type r102schemaNest struct {
	Items []r102schemaNamed          `json:"items"`
	Map   map[string]r102schemaNamed `json:"map"`
	Ptr   *r102schemaNamed           `json:"ptr"`
}

func TestR102schemaSendsClosedValidatesOpen(t *testing.T) {
	s := SchemaFor[r102schemaNest]()
	wire := s.Validator().JSONSchema()
	if wire["additionalProperties"] != false {
		t.Fatalf("the model is sent a closed schema: %v", wire)
	}
	doc := r102schemaDoc(t, `{"items":[{"name":"a","x":1}],"map":{"k":{"name":"b","y":2}},"ptr":{"name":"c","z":3},"top":true}`)
	if err := s.Validator().Validate(doc); err != nil {
		t.Fatalf("unknown keys must be accepted: %v", err)
	}
	// the sent schema was not changed by validating
	if wire["additionalProperties"] != false {
		t.Fatal("validation changed the schema")
	}
	if err := s.Validator().Validate(r102schemaDoc(t, `{"items":[{"name":1}],"map":{},"ptr":null}`)); err == nil {
		t.Error("a wrong type must still fail")
	}
	if err := s.Validator().Validate(r102schemaDoc(t, `{"items":[{}],"map":{},"ptr":null}`)); err == nil {
		t.Error("a missing required key must still fail")
	}
}

// encoding/json matches a key to a field ignoring case, so an undeclared "NAME"
// would overwrite the declared "name" unless it is stripped as zod strips it.
func TestR102schemaStripsUnknownBeforeDecoding(t *testing.T) {
	out := ObjectOutput[r102schemaNamed](ObjectOutputOptions{Schema: SchemaFor[r102schemaNamed]()})
	got, err := out.ParseCompleteOutput(context.Background(), ParseCompleteOutputOptions{Text: `{"name":"right","NAME":"wrong","OPT":"o","Skip":"s","extra":1}`})
	if err != nil {
		t.Fatal(err)
	}
	if got != (r102schemaNamed{Name: "right"}) {
		t.Fatalf("got %+v", got)
	}

	arr := ArrayOutput[r102schemaNamed](ArrayOutputOptions[r102schemaNamed]{ElementSchema: SchemaFor[r102schemaNamed]()})
	elems, err := arr.ParseCompleteOutput(context.Background(), ParseCompleteOutputOptions{Text: `{"elements":[{"name":"right","NAME":"wrong"},{"name":"b","Opt":"x"}]}`})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(elems, []r102schemaNamed{{Name: "right"}, {Name: "b"}}) {
		t.Fatalf("elems = %+v", elems)
	}

	// nested, through slices, maps and pointers
	nest := ObjectOutput[r102schemaNest](ObjectOutputOptions{Schema: SchemaFor[r102schemaNest]()})
	n, err := nest.ParseCompleteOutput(context.Background(), ParseCompleteOutputOptions{
		Text: `{"items":[{"name":"a","NAME":"x"}],"map":{"k":{"name":"b","Name":"y"}},"ptr":{"name":"c","NAME":"z"}}`})
	if err != nil {
		t.Fatal(err)
	}
	if n.Items[0].Name != "a" || n.Map["k"].Name != "b" || n.Ptr.Name != "c" {
		t.Fatalf("n = %+v", n)
	}
}

func TestR102schemaTypedToolStripsUnknown(t *testing.T) {
	var mu sync.Mutex
	var seen []r102schemaNamed
	tool := MustNewTool("t", "", func(_ context.Context, in r102schemaNamed, _ types.ToolExecutionOptions) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, in)
		return "ok", nil
	})
	call, err := ttParse(t, tool, map[string]interface{}{"name": "right", "NAME": "wrong", "extra": true})
	if err != nil {
		t.Fatal(err)
	}
	// The call's input is the validated value: the unknown keys are gone.
	if !reflect.DeepEqual(call.Arguments, map[string]interface{}{"name": "right"}) {
		t.Fatalf("arguments = %v", call.Arguments)
	}
	if _, err := tool.Execute(context.Background(), call.Arguments, types.ToolExecutionOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0].Name != "right" {
		t.Fatalf("seen = %+v", seen)
	}
	// WithToolSchema(SchemaFor[...]) keeps the same rule.
	tool2 := MustNewTool("t", "", ttEcho[r102schemaNamed], WithToolSchema(SchemaFor[r102schemaNamed]()))
	call, err = ttParse(t, tool2, map[string]interface{}{"name": "n", "NAME": "x"})
	if err != nil || !reflect.DeepEqual(call.Arguments, map[string]interface{}{"name": "n"}) {
		t.Fatalf("call = %+v, %v", call.Arguments, err)
	}
}

// ---- typed tool input that is a custom JSON type ----

type r102schemaCustom struct{ V int }

func (c *r102schemaCustom) UnmarshalJSON(b []byte) error {
	var m map[string]int
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	c.V = m["v"]
	return nil
}

// A tool input schema must be an object schema, also for a type that decodes
// itself.
func TestR102schemaCustomInputTypeIsAnObject(t *testing.T) {
	tool := MustNewTool("t", "", ttEcho[r102schemaCustom])
	m := schemaToMap(tool.Parameters.(schema.Schema))
	if m["type"] != "object" {
		t.Fatalf("schema = %v", m)
	}
	got, err := ttRun(t, tool, map[string]interface{}{"v": 3.0})
	if err != nil || got.(r102schemaCustom).V != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := ttParse(t, tool, map[string]interface{}{"v": "x"}); err == nil {
		t.Error("the custom decode failure must make the call invalid")
	}
	// SchemaFor itself keeps describing the type as any JSON value (only the
	// draft-07 marker, as TS zodSchema writes it at every root).
	if m := r102schemaMap[r102schemaCustom](t); len(m) != 1 || m["$schema"] != sfDraft07 {
		t.Errorf("SchemaFor = %v", m)
	}
}

// ---- number handling in typed tools ----

func TestR102schemaTypedToolNumbers(t *testing.T) {
	type in struct {
		I  int     `json:"i"`
		U  uint    `json:"u"`
		I8 int8    `json:"i8"`
		F  float64 `json:"f"`
	}
	tool := MustNewTool("t", "", ttEcho[in])
	ok := func(args map[string]interface{}) in {
		t.Helper()
		got, err := ttRun(t, tool, args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return got.(in)
	}
	if got := ok(map[string]interface{}{"i": 3.0, "u": 4.0, "i8": -128.0, "f": 1e300}); got.I != 3 || got.U != 4 || got.I8 != -128 || got.F != 1e300 {
		t.Fatalf("got %+v", got)
	}
	for name, args := range map[string]map[string]interface{}{
		"fraction into int":  {"i": 3.5, "u": 1.0, "i8": 1.0, "f": 1.0},
		"negative into uint": {"i": 1.0, "u": -1.0, "i8": 1.0, "f": 1.0},
		"int8 overflow":      {"i": 1.0, "u": 1.0, "i8": 128.0, "f": 1.0},
		"int64 overflow":     {"i": 1e30, "u": 1.0, "i8": 1.0, "f": 1.0},
		"json.Number text":   {"i": json.Number("1e30"), "u": 1.0, "i8": 1.0, "f": 1.0},
		"string":             {"i": "3", "u": 1.0, "i8": 1.0, "f": 1.0},
	} {
		if _, err := ttParse(t, tool, args); err == nil {
			t.Errorf("%s: must fail validation, not truncate", name)
		}
	}
}

// ---- nil results ----

func TestR102schemaTypedToolNilResults(t *testing.T) {
	type in struct {
		A string `json:"a"`
	}
	type out struct{ B string }
	args := map[string]interface{}{"a": "x"}
	ptr := MustNewTool("t", "", func(context.Context, in, types.ToolExecutionOptions) (*out, error) { return nil, nil })
	if got, err := ttRun(t, ptr, args); err != nil || got != nil {
		t.Fatalf("a nil *Out must be a nil result, got %#v, %v", got, err)
	}
	val := MustNewTool("t", "", func(context.Context, in, types.ToolExecutionOptions) (*out, error) { return &out{B: "b"}, nil })
	if got, err := ttRun(t, val, args); err != nil || got.(*out).B != "b" {
		t.Fatalf("got %#v, %v", got, err)
	}
	stream := MustNewStreamingTool("t", "", func(context.Context, in, types.ToolExecutionOptions) iter.Seq2[*out, error] {
		return func(yield func(*out, error) bool) { yield(nil, nil) }
	})
	if got, err := ttRun(t, stream, args); err != nil || got != nil {
		t.Fatalf("a streamed nil *Out must be a nil result, got %#v, %v", got, err)
	}
	// A generator that is nil yields nothing.
	none := MustNewStreamingTool("t", "", func(context.Context, in, types.ToolExecutionOptions) iter.Seq2[*out, error] { return nil })
	if got, err := ttRun(t, none, args); err != nil || got != nil {
		t.Fatalf("got %#v, %v", got, err)
	}
}

// SchemaFor shares no mutable state: concurrent builds and validations agree
// (run with -race) and the output is the same every time.
func TestR102schemaConcurrentAndDeterministic(t *testing.T) {
	want, _ := json.Marshal(r102schemaMap[r102schemaHolder](t))
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := SchemaFor[r102schemaHolder]()
			got, _ := json.Marshal(s.Validator().JSONSchema())
			if string(got) != string(want) {
				t.Errorf("schema differs between builds")
			}
			doc := r102schemaDoc(t, `{"tree":[[]],"doc":{"a":{}},"extra":1}`)
			if err := s.Validator().Validate(doc); err != nil {
				t.Errorf("validate: %v", err)
			}
			_ = sfStripUnknown(s, doc)
		}()
	}
	wg.Wait()
}

// ---- field promotion against encoding/json, on generated struct types ----

// r102schemaGenType builds a struct type with embedded structs (also through
// pointers), json tags and shadowed names from a small alphabet, so name
// collisions at every depth are common.
func r102schemaGenType(rng *rand.Rand, depth int) reflect.Type {
	names := []string{"A", "B", "C", "D"}
	tagNames := []string{"", "", "a", "b", "A", "x"}
	var fields []reflect.StructField
	used := map[string]bool{}
	for i := 0; i < 1+rng.Intn(4); i++ {
		name := names[rng.Intn(len(names))]
		if used[name] {
			continue
		}
		used[name] = true
		f := reflect.StructField{Name: name}
		tag := tagNames[rng.Intn(len(tagNames))]
		switch {
		case depth > 0 && rng.Intn(3) == 0:
			f.Type = r102schemaGenType(rng, depth-1)
			f.Anonymous = true
			if rng.Intn(2) == 0 {
				f.Type = reflect.PointerTo(f.Type)
			}
			if rng.Intn(4) == 0 {
				tag = tagNames[2+rng.Intn(4)]
			} else {
				tag = ""
			}
		default:
			f.Type = reflect.TypeFor[string]()
		}
		if tag != "" {
			f.Tag = reflect.StructTag(`json:"` + tag + `"`)
		}
		fields = append(fields, f)
	}
	if len(fields) == 0 {
		fields = append(fields, reflect.StructField{Name: "Z", Type: reflect.TypeFor[string]()})
	}
	return reflect.StructOf(fields)
}

// r102schemaFill sets every string leaf to a distinct text and every pointer.
func r102schemaFill(v reflect.Value, counter *int) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		r102schemaFill(v.Elem(), counter)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			r102schemaFill(v.Field(i), counter)
		}
	case reflect.String:
		*counter++
		v.SetString("v" + strconv.Itoa(*counter))
	}
}

func TestR102schemaFieldPromotionMatchesEncodingJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(20261129))
	checked := 0
	for range 600 {
		typ := r102schemaGenType(rng, 3)
		v := reflect.New(typ).Elem()
		n := 0
		r102schemaFill(v, &n)
		data, err := json.Marshal(v.Interface())
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]interface{}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		fields := sfFields(typ)
		if len(fields) != len(got) {
			t.Fatalf("%v: json writes %s, SchemaFor has %d fields", typ, data, len(fields))
		}
		for _, f := range fields {
			want, ok := got[f.name]
			if !ok {
				t.Fatalf("%v: json writes %s, SchemaFor has %q", typ, data, f.name)
			}
			if fv := v.FieldByIndex(f.index); fv.Kind() == reflect.String && fv.String() != want {
				t.Fatalf("%v: %q is %v in json and %s in SchemaFor (%s)", typ, f.name, want, fv.String(), data)
			}
		}
		// The schema describes exactly those keys, and the document decodes.
		sch := sfSchemaOf(typ, false)
		var doc interface{}
		_ = json.Unmarshal(data, &doc)
		if err := sch.Validator().Validate(doc); err != nil {
			t.Fatalf("%v: %s does not validate: %v", typ, data, err)
		}
		back := reflect.New(typ)
		if err := json.Unmarshal(data, back.Interface()); err != nil {
			t.Fatal(err)
		}
		checked++
	}
	if checked < 600 {
		t.Fatalf("checked %d", checked)
	}
}

type r102schemaLevel int

func (l r102schemaLevel) MarshalText() ([]byte, error) {
	return []byte([]string{"low", "high"}[l]), nil
}
func (l *r102schemaLevel) UnmarshalText(b []byte) error {
	switch string(b) {
	case "low":
		*l = 0
	case "high":
		*l = 1
	default:
		return errors.New("bad level")
	}
	return nil
}

// A type written as text is a string, and its validate rules still apply.
func TestR102schemaTextTypeKeepsEnumTag(t *testing.T) {
	type rec struct {
		L r102schemaLevel `json:"l" validate:"oneof=low high"`
	}
	l := sfProps(t, r102schemaMap[rec](t))["l"].(map[string]interface{})
	if l["type"] != "string" || !reflect.DeepEqual(l["enum"], []interface{}{"low", "high"}) {
		t.Fatalf("l = %v", l)
	}
	r102schemaRoundTrip(t, rec{L: 1})
	if err := sfValid[rec](t, `{"l":"medium"}`); err == nil {
		t.Error("a value outside the enum must fail validation")
	}
}
