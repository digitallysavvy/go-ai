package jsonstr

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r112omitText struct{ S string }

func (t r112omitText) MarshalText() ([]byte, error) { return []byte("T:" + t.S), nil }

type r112omitJSON struct{ N int }

func (j *r112omitJSON) MarshalJSON() ([]byte, error) { return []byte(`{"custom":1}`), nil }

type r112omitPanic struct{}

func (r112omitPanic) MarshalJSON() ([]byte, error) { panic("boom") }

type r112omitBase struct {
	Shared string `json:"shared"`
	Deep   int
}

type r112omitBase2 struct {
	Shared string `json:"shared"`
}

type r112omitKey int

type r112omitFull struct {
	r112omitBase
	*r112omitBase2
	Name    string    `json:"name"`
	Empty   string    `json:"empty,omitempty"`
	Zero    time.Time `json:"zero,omitzero"`
	Quoted  int       `json:"quoted,string"`
	QStr    string    `json:"qstr,string"`
	Skip    string    `json:"-"`
	Dash    string    `json:"-"`
	hidden  string
	Any     interface{}            `json:"any"`
	Ptr     *int                   `json:"ptr"`
	Map     map[string]interface{} `json:"map"`
	Slice   []interface{}          `json:"slice"`
	Text    r112omitText           `json:"text"`
	TextKey map[r112omitText]int   `json:"textKey"`
	IntKey  map[r112omitKey]string `json:"intKey"`
	Raw     json.RawMessage        `json:"raw"`
	Bytes   []byte                 `json:"bytes"`
	Custom  *r112omitJSON          `json:"custom"`
	HTML    string                 `json:"html"`
	Arr     [2]interface{}         `json:"arr"`
}

func r112omitFullValue() r112omitFull {
	one := 1
	return r112omitFull{
		r112omitBase:  r112omitBase{Shared: "s", Deep: 3},
		r112omitBase2: &r112omitBase2{Shared: "t"},
		Name:          "n",
		Quoted:        7,
		QStr:          "q",
		Skip:          "x",
		Dash:          "d",
		hidden:        "h",
		Any:           map[string]interface{}{"z": 1, "a": []interface{}{nil, 1.5, "<&>"}},
		Ptr:           &one,
		Map:           map[string]interface{}{"b": true, "a": nil},
		Slice:         []interface{}{1, "x", nil},
		Text:          r112omitText{"v"},
		TextKey:       map[r112omitText]int{{"k"}: 1},
		IntKey:        map[r112omitKey]string{2: "b", -1: "a"},
		Raw:           json.RawMessage(`{"r":1}`),
		Bytes:         []byte("hi"),
		Custom:        &r112omitJSON{},
		HTML:          "<a&b>\u2028",
		Arr:           [2]interface{}{1, "x"},
	}
}

// Without a func or chan the output is encoding/json's, byte for byte, over
// every kind and option the walker reimplements.
func TestR112omitDifferentialWithEncodingJSON(t *testing.T) {
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	var nilPtr *int
	f := r112omitFullValue()
	for name, v := range map[string]interface{}{
		"nil": nil, "string": "a<b", "int": 3, "float": 1.5, "bool": true,
		"nil map": nilMap, "nil slice": nilSlice, "nil ptr": nilPtr,
		"map":    map[string]interface{}{"b": 1, "a": []interface{}{1, nil, map[string]interface{}{"c": "<"}}},
		"struct": f, "ptr struct": &f,
		"slice of struct":  []interface{}{f, &f},
		"nested ptr iface": map[string]interface{}{"p": &f, "i": interface{}(&f)},
		"typed map":        map[string]string{"a": "b"},
		"int key map":      map[int]interface{}{10: 1, 9: 2},
		"time":             map[string]interface{}{"t": time.Unix(0, 0).UTC()},
		"marshaler":        map[string]interface{}{"m": &r112omitJSON{}, "v": r112omitJSON{}},
		"text":             map[string]interface{}{"t": r112omitText{"x"}},
		"empty struct":     struct{}{},
		"json.Number":      map[string]interface{}{"n": json.Number("12")},
	} {
		want, werr := json.Marshal(v)
		got, gerr := StdMarshalOmittingUnsupported(v)
		if (werr == nil) != (gerr == nil) || string(want) != string(got) {
			t.Errorf("%s:\n got %s (%v)\nwant %s (%v)", name, got, gerr, want, werr)
		}
	}
	// errors agree with encoding/json's for NaN / Inf / complex / bad keys:
	// what the running release encodes is encoded byte for byte, what it
	// rejects is rejected with its error type. (Go 1.27 writes a float key
	// and an interface key holding an integer, and rejects a bool or struct
	// key only in a map that has one; up to Go 1.26 every one of them fails.)
	for name, v := range map[string]interface{}{
		"nan": map[string]interface{}{"x": math.NaN()}, "inf": []interface{}{math.Inf(1)},
		"nan struct": struct{ X float64 }{math.NaN()}, "complex": map[string]interface{}{"c": complex(1, 2)},
		"bad key": map[interface{}]int{1: 1}, "float key": map[float64]int{1: 1},
		"bool key": map[bool]int{true: 1}, "struct key": map[struct{ A int }]int{{1}: 1},
		"empty bool-key map": map[bool]int{}, "nil chan-key map": map[chan int]int(nil),
		"nan key": map[float64]int{math.NaN(): 1}, "iface nil key": map[interface{}]int{nil: 1},
		"iface float key": map[interface{}]int{1.5: 1}, "iface string key": map[interface{}]int{"a": 1},
	} {
		want, werr := json.Marshal(v)
		got, gerr := StdMarshalOmittingUnsupported(v)
		if (werr == nil) != (gerr == nil) || string(want) != string(got) {
			t.Errorf("%s: json %s (%v), ours %s (%v)", name, want, werr, got, gerr)
		}
		if werr != nil && gerr != nil && reflect.TypeOf(werr) != reflect.TypeOf(gerr) {
			t.Errorf("%s: error type %T, ours %T", name, werr, gerr)
		}
	}
}

// A func or chan is omitted from a map member and a struct field, null as an
// element, in every position; the rest of the value is encoded as before.
func TestR112omitFuncChanPositions(t *testing.T) {
	var nilFn func()
	var nilCh chan int
	type withFn struct {
		F  func()      `json:"f"`
		C  chan int    `json:"c"`
		OE func()      `json:"oe,omitempty"`
		P  *func()     `json:"p"`
		I  interface{} `json:"i"`
		A  int         `json:"a"`
	}
	fn := func() {}
	ch := make(chan int)
	for name, tc := range map[string]struct {
		v    interface{}
		want string
	}{
		"map func":            {map[string]interface{}{"f": fn, "a": 1}, `{"a":1}`},
		"map chan":            {map[string]interface{}{"c": ch, "a": 1}, `{"a":1}`},
		"map typed nil func":  {map[string]interface{}{"f": nilFn, "a": 1}, `{"a":1}`},
		"map typed nil chan":  {map[string]interface{}{"c": nilCh, "a": 1}, `{"a":1}`},
		"typed map of func":   {map[string]func(){"f": fn}, `{}`},
		"slice element":       {[]interface{}{1, fn, ch, nilFn, "x"}, `[1,null,null,null,"x"]`},
		"array element":       {[2]interface{}{fn, 2}, `[null,2]`},
		"typed slice of func": {[]func(){fn, nil}, `[null,null]`},
		"nested":              {map[string]interface{}{"o": map[string]interface{}{"f": fn, "k": []interface{}{map[string]interface{}{"c": ch, "z": 1}}}}, `{"o":{"k":[{"z":1}]}}`},
		"behind pointer":      {&map[string]interface{}{"f": fn, "a": 1}, `{"a":1}`},
		"behind interface":    {map[string]interface{}{"i": interface{}(map[string]interface{}{"f": fn}), "a": 1}, `{"a":1,"i":{}}`},
		"pointer to func":     {map[string]interface{}{"p": &fn, "a": 1}, `{"a":1}`},
		"struct fields":       {withFn{F: fn, C: ch, OE: fn, P: &fn, I: fn, A: 2}, `{"a":2}`},
		"struct ptr":          {&withFn{F: fn, A: 3}, `{"p":null,"i":null,"a":3}`},
		"struct in map":       {map[string]interface{}{"s": withFn{F: fn, A: 4}}, `{"s":{"p":null,"i":null,"a":4}}`},
		"struct in slice":     {[]interface{}{withFn{C: ch, A: 5}}, `[{"p":null,"i":null,"a":5}]`},
		"embedded":            {struct{ withFn }{withFn{F: fn, A: 6}}, `{"p":null,"i":null,"a":6}`},
		"all omitted":         {map[string]interface{}{"f": fn}, `{}`},
	} {
		got, err := StdMarshalOmittingUnsupported(tc.v)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %s (%v), want %s", name, got, err, tc.want)
		}
	}
	for name, v := range map[string]interface{}{"top func": fn, "top chan": ch, "top ptr to func": &fn} {
		if _, err := StdMarshalOmittingUnsupported(v); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestR112omitErrorsStay(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	type node struct{ Next *node }
	n := &node{}
	n.Next = n
	for name, v := range map[string]interface{}{
		"cycle map": cyc, "cycle struct": n, "cycle with func": map[string]interface{}{"f": func() {}, "c": cyc},
	} {
		if _, err := StdMarshalOmittingUnsupported(v); !errors.Is(err, cycleguard.ErrCycle) {
			t.Errorf("%s: err %v, want a cycle", name, err)
		}
	}
	for name, v := range map[string]interface{}{
		"panic": r112omitPanic{}, "panic member": map[string]interface{}{"a": r112omitPanic{}, "f": func() {}},
		"panic field": struct {
			P r112omitPanic
			F func()
		}{},
	} {
		_, err := StdMarshalOmittingUnsupported(v)
		var pe *MarshalPanicError
		if !errors.As(err, &pe) || !errors.Is(err, cycleguard.ErrMarshalPanic) {
			t.Errorf("%s: err %v, want a marshaler panic", name, err)
		}
	}
	var deep interface{} = "x"
	for i := 0; i < cycleguard.MaxDepth+5; i++ {
		deep = []interface{}{deep}
	}
	if _, err := StdMarshalOmittingUnsupported(deep); !errors.Is(err, cycleguard.ErrTooDeep) {
		t.Errorf("deep: err %v", err)
	}
	if _, err := StdMarshalOmittingUnsupported(map[string]interface{}{"f": func() {}, "n": math.NaN()}); err == nil {
		t.Error("NaN beside a func was accepted")
	}
}

// The caller's value is not modified.
func TestR112omitDoesNotMutate(t *testing.T) {
	fn := func() {}
	m := map[string]interface{}{"f": fn, "a": []interface{}{fn, 1}, "s": struct{ F func() }{fn}}
	if _, err := StdMarshalOmittingUnsupported(m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 3 || m["f"] == nil || len(m["a"].([]interface{})) != 2 || m["a"].([]interface{})[0] == nil || m["s"].(struct{ F func() }).F == nil {
		t.Fatalf("value modified: %v", m)
	}
	if !strings.Contains(r112omitJoin(StdMarshalOmittingUnsupported(map[string]interface{}{"a": 1})), `"a":1`) {
		t.Fatal("sanity")
	}
}

func r112omitJoin(b []byte, _ error) string { return string(b) }
