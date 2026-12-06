package schema

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

// The properties of a struct schema are the members the running release's
// encoding/json writes, for tag names the releases read differently (a quote,
// a backslash, a trailing option text, an apostrophe that makes two names
// collide, a symbol). Each tag alone in a struct, and all of them together.
func TestR121StructSchemaPropertiesAreTheMembersTheEncoderWrites(t *testing.T) {
	tags := []string{"a b", "a'b", "a'c", `x"y`, `p\q`, "n ", "é", "o,omitempty", "s,string", "k€", "t,string<", "m\tn", "u'", "'q'"}
	check := func(name string, fields []reflect.StructField) {
		t.Helper()
		typ := reflect.StructOf(fields)
		val := reflect.New(typ).Elem()
		for i := range fields {
			val.Field(i).SetInt(int64(i + 1))
		}
		raw, err := json.Marshal(val.Interface())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var written map[string]json.RawMessage
		if err := json.Unmarshal(raw, &written); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		sj := r82integSchemaJSON(t, val.Interface())
		if err := json.Unmarshal([]byte(sj), &doc); err != nil {
			t.Fatal(err)
		}
		var want, got []string
		for k := range written {
			want = append(want, k)
		}
		for k := range doc.Properties {
			got = append(got, k)
		}
		sort.Strings(want)
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema properties %q, encoder members %q (value %s)", name, got, want, raw)
		}
	}
	var all []reflect.StructField
	for i, tag := range tags {
		f := reflect.StructField{Name: "F" + strconv.Itoa(i), Type: reflect.TypeOf(0), Tag: reflect.StructTag(`json:` + strconv.Quote(tag))}
		check("alone "+strconv.Quote(tag), []reflect.StructField{f})
		all = append(all, f)
	}
	check("all together", all)
}
