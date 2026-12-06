package reflectfill

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type named string

type inner struct {
	Label string `json:"label"`
	N     int16  `json:"n"`
}

type embeddedHidden struct {
	Shown string `json:"shown"`
}

// rich covers every kind the helper must handle. Every field is JSON
// round-trippable, so Unmarshal(Marshal(Fill(rich))) must equal the fill.
type rich struct {
	inner
	embeddedHidden
	S       string                 `json:"s"`
	Named   named                  `json:"named"`
	B       bool                   `json:"b"`
	I       int                    `json:"i"`
	I8      int8                   `json:"i8"`
	I64     int64                  `json:"i64"`
	U       uint                   `json:"u"`
	U64     uint64                 `json:"u64"`
	F32     float32                `json:"f32"`
	F64     float64                `json:"f64"`
	Bytes   []byte                 `json:"bytes"`
	Raw     json.RawMessage        `json:"raw"`
	Num     json.Number            `json:"num"`
	When    time.Time              `json:"when"`
	Dur     time.Duration          `json:"dur"`
	Ptr     *inner                 `json:"ptr"`
	PtrStr  *string                `json:"ptrStr"`
	Strs    []string               `json:"strs"`
	Ptrs    []*inner               `json:"ptrs"`
	Arr     [2]int                 `json:"arr"`
	MapS    map[string]string      `json:"mapS"`
	MapI    map[int]inner          `json:"mapI"`
	MapAny  map[string]interface{} `json:"mapAny"`
	Any     interface{}            `json:"any"`
	Deep    map[string][]*inner    `json:"deep"`
	Tagless string
	Omit    string `json:"omit,omitempty"`
	Dash    string `json:"-"`
	hidden  string
	Fn      func()          `json:"-"`
	Ch      chan int        `json:"-"`
	Stringr fmt.Stringer    `json:"-"`
	Nest    struct{ X int } `json:"nest"`
}

type node struct {
	Name string           `json:"name"`
	Next *node            `json:"next"`
	Kids []node           `json:"kids"`
	By   map[string]*node `json:"by"`
}

type tree []tree

type selfPtr *selfPtr

func modes() map[string]Config {
	return map[string]Config{
		"ordinary":     {},
		"adversarial":  {Mode: Adversarial},
		"adversarial7": {Mode: Adversarial, Seed: 7},
	}
}

func TestFillRoundTripsThroughJSON(t *testing.T) {
	for name, c := range modes() {
		t.Run(name, func(t *testing.T) {
			var a rich
			FillPtr(&a, c)
			data, err := json.Marshal(a)
			if err != nil {
				t.Fatalf("FillPtr(rich, %s): value does not marshal: %v", name, err)
			}
			var back rich
			if err := json.Unmarshal(data, &back); err != nil {
				t.Fatalf("FillPtr(rich, %s): Unmarshal(Marshal(x)): %v\njson: %s", name, err, data)
			}
			a.Dash, a.Fn, a.Ch, a.Stringr = "", nil, nil, nil // tagged "-" or not encodable
			a.Omit = back.Omit                                // omitempty: kept when non-empty, checked below
			if !reflect.DeepEqual(a, back) {
				t.Errorf("FillPtr(rich, %s): round trip changed the value\nbefore: %+v\nafter:  %+v", name, a, back)
			}
		})
	}
}

func TestFillOrdinaryHasNoZeroLeaf(t *testing.T) {
	var a rich
	FillPtr(&a, Config{})
	for _, f := range Fields(reflect.TypeOf(a)) {
		switch f.Path {
		case "Fn", "Ch", "Stringr": // not fillable kinds
			continue
		}
		if reflect.ValueOf(a).FieldByIndex(f.Index).IsZero() {
			t.Errorf("Ordinary fill left field %s (%s) zero; fix reflectfill (fill.go, builder.fill)", f.Path, f.Type)
		}
	}
	if a.hidden != "" {
		t.Errorf("unexported field was written")
	}
	if a.Fn != nil || a.Ch != nil || a.Stringr != nil {
		t.Errorf("func, chan or non-empty interface field was written")
	}
}

func TestFillIsDeterministic(t *testing.T) {
	for name, c := range modes() {
		a, b := Fill(reflect.TypeOf(rich{}), c).Interface(), Fill(reflect.TypeOf(rich{}), c).Interface()
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: two fills with the same config differ", name)
		}
	}
}

func TestSeedChangesAdversarialStrings(t *testing.T) {
	seen := map[string]bool{}
	for seed := int64(0); seed < 40; seed++ {
		var a rich
		FillPtr(&a, Config{Mode: Adversarial, Seed: seed})
		seen[a.S] = true
	}
	if len(seen) < 5 {
		t.Errorf("40 seeds gave only %d distinct adversarial strings; the seed is not used", len(seen))
	}
}

func TestOrdinaryStringsAreNotAdversarial(t *testing.T) {
	var a rich
	FillPtr(&a, Config{})
	for _, s := range []string{a.S, string(a.Named), a.Tagless, a.Label, a.Shown} {
		if !strings.HasPrefix(s, "sample ") {
			t.Errorf("Ordinary string %q does not start with \"sample \"", s)
		}
	}
	var adv rich
	FillPtr(&adv, Config{Mode: Adversarial})
	if adv.I8 != 127 || adv.U64 != ^uint64(0) || adv.I64 != 1<<63-1 {
		t.Errorf("Adversarial integers are not the widest of each width: %d %d %d", adv.I8, adv.U64, adv.I64)
	}
	if _, ok := adv.MapS[""]; !ok {
		t.Errorf("Adversarial map has no empty key: %v", adv.MapS)
	}
}

func TestFieldsListing(t *testing.T) {
	fs := Fields(reflect.TypeOf(&rich{})) // pointer is dereferenced
	byPath := map[string]Field{}
	for _, f := range fs {
		byPath[f.Path] = f
	}
	for _, want := range []struct{ path, key string }{
		{"Label", "label"}, {"Shown", "shown"}, // promoted through embedded structs
		{"S", "s"}, {"Tagless", "Tagless"}, {"Omit", "omit"}, {"Dash", ""},
	} {
		f, ok := byPath[want.path]
		if !ok {
			t.Errorf("Fields missing %s", want.path)
			continue
		}
		if f.JSONKey != want.key {
			t.Errorf("Fields %s: JSONKey %q, want %q", want.path, f.JSONKey, want.key)
		}
	}
	if !byPath["Omit"].OmitEmpty || byPath["S"].OmitEmpty {
		t.Errorf("OmitEmpty wrong: Omit=%v S=%v", byPath["Omit"].OmitEmpty, byPath["S"].OmitEmpty)
	}
	if _, ok := byPath["hidden"]; ok {
		t.Errorf("Fields listed unexported field hidden")
	}
	if _, ok := byPath["inner"]; ok {
		t.Errorf("Fields listed the embedded struct itself instead of flattening it")
	}
}

func TestEachPopulatesExactlyOneField(t *testing.T) {
	typ := reflect.TypeOf(rich{})
	want := len(Fields(typ))
	got := 0
	for name, c := range modes() {
		got = 0
		Each(typ, c, func(f Field, p any) {
			got++
			rv := reflect.ValueOf(p).Elem()
			for _, g := range Fields(typ) {
				z := rv.FieldByIndex(g.Index).IsZero()
				if g.Path == f.Path {
					if z && g.Type.Kind() != reflect.Func && g.Type.Kind() != reflect.Chan && g.Type.Kind() != reflect.Interface {
						// adversarial strings may legitimately be ""; only flag other kinds
						if c.Mode != Adversarial || g.Type.Kind() != reflect.String {
							t.Errorf("Each(%s): field %s was not populated", name, f.Path)
						}
					}
				} else if !z {
					t.Errorf("Each(%s) for field %s also populated %s", name, f.Path, g.Path)
				}
			}
		})
		if got != want {
			t.Errorf("Each(%s) reported %d fields, Fields lists %d", name, got, want)
		}
	}
}

func TestEachSkip(t *testing.T) {
	skip := func(path string, sf reflect.StructField) bool { return sf.Name == "S" || sf.Tag.Get("json") == "-" }
	n := 0
	Each(reflect.TypeOf(rich{}), Config{Skip: skip}, func(f Field, _ any) {
		n++
		if f.Path == "S" || f.JSONKey == "" {
			t.Errorf("Each reported skipped field %s", f.Path)
		}
	})
	if n == 0 {
		t.Fatal("Each reported nothing")
	}
	var a rich
	FillPtr(&a, Config{Skip: skip})
	if a.S != "" || a.Dash != "" || a.Label == "" {
		t.Errorf("Skip not honored by FillPtr: S=%q Dash=%q Label=%q", a.S, a.Dash, a.Label)
	}
}

func TestFillFieldLeavesOthersZero(t *testing.T) {
	var a rich
	f := Fields(reflect.TypeOf(a))[2]
	FillField(&a, f, Config{})
	if reflect.ValueOf(a).FieldByIndex(f.Index).IsZero() {
		t.Fatalf("FillField did not populate %s", f.Path)
	}
	// a second FillField on another field must not clear the first
	g := Fields(reflect.TypeOf(a))[3]
	FillField(&a, g, Config{})
	if reflect.ValueOf(a).FieldByIndex(f.Index).IsZero() {
		t.Errorf("FillField on %s cleared %s", g.Path, f.Path)
	}
}

func TestRecursiveTypesEndAtMaxDepth(t *testing.T) {
	for _, md := range []int{1, 2, 3} {
		for name, c := range modes() {
			c.MaxDepth = md
			var n node
			FillPtr(&n, c)
			if _, err := json.Marshal(n); err != nil {
				t.Errorf("MaxDepth=%d %s: recursive node does not marshal: %v", md, name, err)
			}
			if d := depth(&n); d > md+2 {
				t.Errorf("MaxDepth=%d %s: node chain depth %d", md, name, d)
			}
		}
	}
	var tr tree
	FillPtr(&tr, Config{Mode: Adversarial})
	if _, err := json.Marshal(tr); err != nil {
		t.Errorf("acyclic Adversarial fill of type tree does not marshal: %v", err)
	}
}

func depth(n *node) int {
	if n == nil {
		return 0
	}
	m := depth(n.Next)
	for i := range n.Kids {
		m = max(m, depth(&n.Kids[i]))
	}
	for _, k := range n.By {
		m = max(m, depth(k))
	}
	return m + 1
}

func TestCyclicLinksBack(t *testing.T) {
	c := Config{Mode: Adversarial, Cyclic: true}

	var n node
	FillPtr(&n, c)
	if n.Next == nil || n.Next.Next != n.Next {
		t.Errorf("Cyclic: node.Next does not point back at an ancestor")
	}

	var s selfPtr
	FillPtr(&s, c)
	if s == nil || *s != s {
		t.Errorf("Cyclic: type P *P is not a self pointer")
	}

	var tr tree
	FillPtr(&tr, c)
	if len(tr) == 0 || len(tr[0]) == 0 || &tr[0][0] != &tr[0] {
		t.Errorf("Cyclic: type Tree []Tree element does not share the outer backing array")
	}

	var a struct{ Any interface{} }
	FillPtr(&a, c)
	m, ok := a.Any.(map[string]interface{})
	if !ok {
		t.Fatalf("Cyclic: interface field is %T", a.Any)
	}
	if reflect.ValueOf(m["self"]).UnsafePointer() != reflect.ValueOf(m).UnsafePointer() {
		t.Errorf("Cyclic: interface map does not contain itself")
	}

	// Oracle: encoding/json reports every one of them as a cycle (a pointer
	// loop is cycleguard's to report: Go 1.27's encoder would not stop on it).
	for name, v := range map[string]any{"node": &n, "selfPtr": s, "tree": tr, "any": m} {
		err := cycleguard.FindJSONLoop(v)
		if err == nil {
			_, err = json.Marshal(v)
		}
		if err == nil {
			t.Errorf("Cyclic %s: encoding/json marshaled it; the value is not cyclic", name)
		}
	}
}

func TestCyclicIsIgnoredInOrdinaryMode(t *testing.T) {
	var n node
	FillPtr(&n, Config{Cyclic: true})
	if _, err := json.Marshal(n); err != nil {
		t.Errorf("Ordinary mode with Cyclic set built a cycle: %v", err)
	}
}

func TestMisuseFailsLoudly(t *testing.T) {
	cases := map[string]func(){
		"Fields(int)":        func() { Fields(reflect.TypeOf(0)) },
		"FillPtr(value)":     func() { FillPtr(rich{}, Config{}) },
		"FillPtr(nil ptr)":   func() { FillPtr((*rich)(nil), Config{}) },
		"FillField(*int)":    func() { FillField(new(int), Field{}, Config{}) },
		"FillField(nil ptr)": func() { FillField((*rich)(nil), Field{}, Config{}) },
	}
	for name, fn := range cases {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Errorf("%s did not panic", name)
				} else if s, _ := r.(string); !strings.Contains(s, "reflectfill.") {
					t.Errorf("%s panic does not name reflectfill: %v", name, r)
				}
			}()
			fn()
		}()
	}
}
