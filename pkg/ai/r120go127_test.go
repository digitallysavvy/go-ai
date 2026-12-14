package ai

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

// The members sfFields lists for a struct are the members the running
// release's encoding/json writes: tag names (a quote, backslash or U+2028 in
// a name), the name collision a malformed tag can cause, and the ,string
// option all differ between Go 1.26 and Go 1.27.
func TestR120go127FieldsAreTheMembersTheEncoderWrites(t *testing.T) {
	tags := []string{"a b", "a'b", "a'c", `x"y`, `p\q`, "n ", "é", "o,omitempty", "s,string", "t,string<", "u,omitempty,string"}
	var fields []reflect.StructField
	for i, tag := range tags {
		fields = append(fields, reflect.StructField{
			Name: "F" + strconv.Itoa(i), Type: reflect.TypeOf(0),
			Tag: reflect.StructTag(`json:"` + escape120(tag) + `"`),
		})
	}
	typ := reflect.StructOf(fields)
	val := reflect.New(typ).Elem()
	for i := range fields {
		val.Field(i).SetInt(int64(i + 1))
	}
	raw, err := json.Marshal(val.Interface())
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]json.RawMessage
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	var want, got []string
	for name, v := range written {
		want = append(want, name+"="+(map[bool]string{true: "quoted", false: "plain"})[len(v) > 0 && v[0] == '"'])
	}
	for _, f := range sfFields(typ) {
		got = append(got, f.name+"="+(map[bool]string{true: "quoted", false: "plain"})[f.quoted])
	}
	sort.Strings(want)
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sfFields = %q, encoding/json wrote %s (%q)", got, raw, want)
	}
}

func escape120(tag string) string {
	b, _ := json.Marshal(tag)
	return string(b[1 : len(b)-1])
}
