package providerutils

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TestR109provWithoutTypedNilSchemas: typed nil schemas are taken out in a
// copy; the caller's options are not modified; options with nothing to take
// out come back as the same pointer.
func TestR109provWithoutTypedNilSchemas(t *testing.T) {
	if WithoutTypedNilSchemas(nil) != nil {
		t.Fatal("nil options must stay nil")
	}
	real := map[string]interface{}{"type": "object"}
	plain := &provider.GenerateOptions{
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: real},
		Tools:          []types.Tool{{Name: "a", Parameters: real}, {Name: "b"}},
	}
	if WithoutTypedNilSchemas(plain) != plain {
		t.Error("options without a typed nil schema must be returned as they are")
	}
	if got := WithoutTypedNilSchemas(&provider.GenerateOptions{}); got == nil {
		t.Error("empty options returned nil")
	}
	for name, nilSchema := range map[string]interface{}{
		"validator": (*schema.JSONSchemaValidator)(nil),
		"struct":    (*schema.StructValidator)(nil),
		"simple":    (*schema.SimpleJSONSchema)(nil),
		"ordered":   (*schema.OrderedSchema)(nil),
		"map":       map[string]interface{}(nil),
	} {
		in := &provider.GenerateOptions{
			ResponseFormat: &provider.ResponseFormat{Type: "json", Name: "n", Schema: nilSchema},
			Tools:          []types.Tool{{Name: "a", Parameters: nilSchema}, {Name: "b", Parameters: real}},
		}
		got := WithoutTypedNilSchemas(in)
		if got == in {
			t.Errorf("%s: no copy returned", name)
			continue
		}
		if got.ResponseFormat.Schema != nil || got.Tools[0].Parameters != nil {
			t.Errorf("%s: typed nil kept: %#v %#v", name, got.ResponseFormat.Schema, got.Tools[0].Parameters)
		}
		if got.ResponseFormat.Type != "json" || got.ResponseFormat.Name != "n" || got.Tools[1].Parameters == nil || got.Tools[0].Name != "a" {
			t.Errorf("%s: other fields lost: %+v", name, got)
		}
		if in.ResponseFormat.Schema == nil || in.Tools[0].Parameters == nil {
			t.Errorf("%s: the caller's options were modified", name)
		}
	}
}

type r109provInner struct {
	N    *int                      `json:"n"`
	Name *string                   `json:"name,omitempty"`
	Nil  *string                   `json:"nilField"`
	M    map[string]interface{}    `json:"m"`
	List []*r109provInner          `json:"list"`
	Sub  *r109provInner            `json:"sub"`
	Any  interface{}               `json:"any"`
	Rec  map[string]*r109provInner `json:"rec"`
}

// r109provChain wraps v in depth pointers: depth 1 is *T, 2 is **T, ...
func r109provChain(v *r109provInner, depth int) interface{} {
	var cur interface{} = v
	for i := 1; i < depth; i++ {
		rv := reflect.New(reflect.TypeOf(cur))
		rv.Elem().Set(reflect.ValueOf(cur))
		cur = rv.Interface()
	}
	return cur
}

// TestR109provOptionCleanerPointerChains: pointer chains up to depth 10 to a
// struct with pointer fields clean exactly like the plain pointer (nil fields
// dropped, nested pointers followed), at the top of an option and nested in a
// map, a slice and a struct field; a chain far over the bound is not dropped.
func TestR109provOptionCleanerPointerChains(t *testing.T) {
	n := 7
	s := "x"
	mk := func() *r109provInner {
		return &r109provInner{N: &n, Name: &s, M: map[string]interface{}{"k": 1}, List: []*r109provInner{{N: &n}, nil},
			Sub: &r109provInner{Name: &s}, Any: &r109provInner{N: &n}, Rec: map[string]*r109provInner{"a": {N: &n}, "b": nil}}
	}
	want := NormalizeOptionsJSON(map[string]interface{}{"o": mk()})
	if _, ok := want["o"].(map[string]interface{}); !ok {
		t.Fatalf("plain pointer not an object: %#v", want)
	}
	if _, has := want["o"].(map[string]interface{})["nilField"]; has {
		t.Fatalf("nil field not pruned: %#v", want)
	}
	for depth := 1; depth <= 10; depth++ {
		got := NormalizeOptionsJSON(map[string]interface{}{"o": r109provChain(mk(), depth)})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("depth %d: got %#v\nwant %#v", depth, got, want)
		}
		nested := NormalizeOptionsJSON(map[string]interface{}{"o": []interface{}{map[string]interface{}{"x": r109provChain(mk(), depth)}}})
		wantNested := NormalizeOptionsJSON(map[string]interface{}{"o": []interface{}{map[string]interface{}{"x": mk()}}})
		if !reflect.DeepEqual(nested, wantNested) {
			t.Errorf("depth %d nested: got %#v\nwant %#v", depth, nested, wantNested)
		}
		obj, err := ParseProviderOptions("p", map[string]interface{}{"p": r109provChain(mk(), depth)}, OptionSchema{"n": OptNumber})
		if err != nil || obj["n"] != float64(7) {
			t.Errorf("depth %d: ParseProviderOptions = %v, %v", depth, obj, err)
		}
	}
	// Far over the bound: the option is neither dropped nor does the call hang.
	deep := NormalizeOptionsJSON(map[string]interface{}{"o": r109provChain(mk(), maxOptionPointerChain+5), "b": 1})
	if deep["o"] == nil || deep["b"] != float64(1) {
		t.Errorf("a deep pointer chain was dropped: %#v", deep)
	}
}
