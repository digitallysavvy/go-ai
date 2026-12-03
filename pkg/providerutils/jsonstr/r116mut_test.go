package jsonstr

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Round 116 mutation survivors of omit_unsupported.go: the shapes a struct
// that holds a func (so it takes the walking path, not json.Marshal) must
// encode like encoding/json does. The expected text is what json.Marshal
// writes for the same value without the func member.

type r116mutE1 struct{ X, Y int }
type r116mutE2 struct{ X, W int }
type r116mute1 struct{ X int }
type R116mutInt int
type r116mutint int

func fn() {}

type r116mutEmbedExported struct {
	r116mutE1
	Fn func()
	Z  int
}
type R116mutExp struct{ X, Y int }
type r116mutEmbedExportedPtr struct {
	*R116mutExp
	Fn func()
}
type r116mutEmbedPtr struct {
	*r116mutE1
	Fn func()
}
type r116mutEmbedUnexported struct {
	r116mute1
	Fn func()
}
type r116mutEmbedUnexportedPtr struct {
	*r116mute1
	Fn func()
}
type r116mutEmbedNamed struct {
	r116mutE1 `json:"e"`
	Fn        func()
}
type r116mutEmbedSkipped struct {
	r116mutE1 `json:"-"`
	Fn        func()
	Z         int
}
type r116mutEmbedScalar struct {
	R116mutInt
	r116mutint
	Fn func()
}
type r116mutEmbedConflict struct {
	r116mutE1
	r116mutE2
	Fn func()
}
type r116mutEmbedConflictTagged struct {
	r116mutE1
	r116mutE2 `json:",omitempty"`
	W         int `json:"X"`
	Fn        func()
}
type r116mutEmbedShallow struct {
	r116mutE1
	X  string
	Fn func()
}
type r116mutEmbedTagOpts struct {
	r116mutE1 `json:",omitempty"`
	Fn        func()
}

type r116mutZero struct{ N int }

func (z r116mutZero) IsZero() bool { return z.N == 7 }

type r116mutZeroP struct{ N int }

func (z *r116mutZeroP) IsZero() bool { return z.N == 7 }

type r116mutQuoted int

func (q *r116mutQuoted) MarshalJSON() ([]byte, error) { return []byte(`"q"`), nil }

type r116mutZeroFields struct {
	A  r116mutZero  `json:"a,omitzero"`
	B  r116mutZeroP `json:"b,omitzero"`
	P  *r116mutZero `json:"p,omitzero"`
	I  fmtZeroer    `json:"i,omitzero"`
	Fn func()
}

type fmtZeroer interface{ IsZero() bool }

type r116mutQuotedField struct {
	Q  r116mutQuoted `json:"q,string"`
	N  int           `json:"n,string"`
	Fn func()
}

func TestR116mutOmittingStructShapes(t *testing.T) {
	e1 := r116mutE1{1, 2}
	e2 := r116mutE2{3, 4}
	e1p := &r116mute1{9}
	for name, c := range map[string]struct {
		v    any
		want string
	}{
		"embedded exported struct":      {r116mutEmbedExported{e1, fn, 3}, `{"X":1,"Y":2,"Z":3}`},
		"embedded pointer":              {r116mutEmbedPtr{&e1, fn}, `{"X":1,"Y":2}`},
		"embedded exported pointer":     {r116mutEmbedExportedPtr{&R116mutExp{1, 2}, fn}, `{"X":1,"Y":2}`},
		"embedded exported nil pointer": {r116mutEmbedExportedPtr{nil, fn}, `{}`},
		"embedded nil pointer":          {r116mutEmbedPtr{nil, fn}, `{}`},
		"embedded unexported struct":    {r116mutEmbedUnexported{r116mute1{5}, fn}, `{"X":5}`},
		"embedded unexported pointer":   {r116mutEmbedUnexportedPtr{e1p, fn}, `{"X":9}`},
		"embedded unexported nil ptr":   {r116mutEmbedUnexportedPtr{nil, fn}, `{}`},
		"embedded with a name tag":      {r116mutEmbedNamed{e1, fn}, `{"e":{"X":1,"Y":2}}`},
		"embedded skipped by tag":       {r116mutEmbedSkipped{e1, fn, 7}, `{"Z":7}`},
		"embedded scalars":              {r116mutEmbedScalar{5, 6, fn}, `{"R116mutInt":5}`},
		"conflicting names are dropped": {r116mutEmbedConflict{e1, e2, fn}, `{"Y":2,"W":4}`},
		"a tagged name wins":            {r116mutEmbedConflictTagged{e1, e2, 8, fn}, `{"Y":2,"W":4,"X":8}`},
		"the shallowest name wins":      {r116mutEmbedShallow{e1, "s", fn}, `{"Y":2,"X":"s"}`},
		"embedded with options only":    {r116mutEmbedTagOpts{r116mutE1{}, fn}, `{"X":0,"Y":0}`},
	} {
		got, err := StdMarshalOmittingUnsupported(c.v)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s %v, want %s", name, got, err, c.want)
		}
	}
}

func TestR116mutOmittingOmitzeroAndQuoted(t *testing.T) {
	z := &r116mutZero{7}
	// omitzero asks the type's own IsZero (on the value, on the address, through
	// a pointer or an interface): N == 7 is "zero" and omitted, 1 is written.
	v := r116mutZeroFields{A: r116mutZero{7}, B: r116mutZeroP{7}, P: z, I: r116mutZero{7}, Fn: fn}
	got, err := StdMarshalOmittingUnsupported(v)
	if err != nil || string(got) != `{}` {
		t.Errorf("zero values: %s %v", got, err)
	}
	v = r116mutZeroFields{A: r116mutZero{1}, B: r116mutZeroP{1}, P: &r116mutZero{1}, I: r116mutZero{1}, Fn: fn}
	got, err = StdMarshalOmittingUnsupported(v)
	if err != nil || string(got) != `{"a":{"N":1},"b":{"N":1},"p":{"N":1},"i":{"N":1}}` {
		t.Errorf("non-zero values: %s %v", got, err)
	}
	// A pointer-receiver marshaler of an addressable field owns the value:
	// ",string" does not quote it again (behind a pointer the field is addressable).
	q := &r116mutQuotedField{Q: 1, N: 2, Fn: fn}
	got, err = StdMarshalOmittingUnsupported(q)
	if err != nil || string(got) != `{"q":"q","n":"2"}` {
		t.Errorf("quoted: %s %v", got, err)
	}
}

type r116mutKey struct{ s string }

func (k *r116mutKey) MarshalText() ([]byte, error) { return []byte(k.s), nil }

type r116mutBadKey int

func (r116mutBadKey) MarshalText() ([]byte, error) { return nil, errors.New("no key") }

// A nil pointer map key that has a text marshaler is the empty name (the
// marshaler is not called); a key whose marshaler fails fails the encoding;
// keys come out sorted.
func TestR116mutOmittingMapKeys(t *testing.T) {
	got, err := StdMarshalOmittingUnsupported(map[*r116mutKey]any{nil: 1, {"b"}: fn, {"a"}: 2})
	if err != nil || string(got) != `{"":1,"a":2}` {
		t.Errorf("%s %v", got, err)
	}
	if _, err := StdMarshalOmittingUnsupported(map[r116mutBadKey]any{1: fn}); err == nil {
		t.Error("a failing key marshaler must fail the encoding")
	}
	if _, err := json.Marshal(map[r116mutBadKey]any{1: 1}); err == nil {
		t.Error("oracle")
	}
}

// The prefilters agree with their documentation: needsWalk is false for a type
// whose func / chan / interface lies below a marshaler, behind a "-" tag or in
// an unexported field, and true for an unexported embedded struct holding one.
func TestR116mutNeedsWalkAndHoldsFuncOrChan(t *testing.T) {
	type dash struct {
		F func() `json:"-"` //nolint:unused // read by the type walk
	}
	type unexportedField struct{ f func() } //nolint:unused // read by the type walk
	type inEmbedded struct{ r116mutEmbedUnexportedAny }
	type owned struct{ F func() }
	type embeddedFunc struct{ r116mutFnT } //nolint:unused // read by the type walk
	for name, c := range map[string]struct {
		t    reflect.Type
		addr bool
		want bool
	}{
		"func":                          {reflect.TypeOf(fn), false, true},
		"interface":                     {reflect.TypeOf((*any)(nil)).Elem(), false, true},
		"plain struct":                  {reflect.TypeOf(r116mutE1{}), false, false},
		"dash tag":                      {reflect.TypeOf(dash{}), false, false},
		"unexported field":              {reflect.TypeOf(unexportedField{}), false, false},
		"unexported embedded struct":    {reflect.TypeOf(inEmbedded{}), false, true},
		"pointer-receiver marshaler":    {reflect.TypeOf(r116mutPtrOwner{}), false, true},
		"pointer-receiver, addressable": {reflect.TypeOf(r116mutPtrOwner{}), true, false},
		"value marshaler":               {reflect.TypeOf(r116mutValOwner{}), false, false},
		"map of func":                   {reflect.TypeOf(map[string]func(){}), false, true},
		"slice of plain":                {reflect.TypeOf([]int{}), false, false},
		"owned":                         {reflect.TypeOf(owned{}), false, true},
		"unexported embedded func type": {reflect.TypeOf(embeddedFunc{}), false, false},
	} {
		if got := needsWalk(c.t, c.addr); got != c.want {
			t.Errorf("%s: needsWalk %v, want %v", name, got, c.want)
		}
	}
	var nilPtr *r116mutPtrOwner
	for name, c := range map[string]struct {
		v    any
		want bool
	}{
		"nil pointer":                 {nilPtr, false},
		"pointer with a marshaler":    {&r116mutPtrOwner{F: fn}, false},
		"interface holding a func":    {[]any{fn}, true},
		"map holding a func":          {map[string]any{"a": fn}, true},
		"plain slice":                 {[]int{1}, false},
		"array of funcs":              {[1]func(){fn}, true},
		"struct with a nil interface": {struct{ A any }{}, false},
	} {
		if got := holdsFuncOrChan(reflect.ValueOf(c.v)); got != c.want {
			t.Errorf("%s: holdsFuncOrChan %v, want %v", name, got, c.want)
		}
	}
	if s := strings.TrimSpace("x"); s == "" {
		t.Fatal()
	}
}

type r116mutEmbedUnexportedAny struct{ F func() }
type r116mutPtrOwner struct{ F func() }

func (*r116mutPtrOwner) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

type r116mutValOwner struct{ F func() }

func (r116mutValOwner) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

type r116mutFnT func() //nolint:unused // embedded above
