// Package reflectfill populates any Go type with a deterministic value, for
// tests only. It exists so that table tests can be written over "every field of
// every options struct" or "every registered JSON type" without a hand-written
// value per type.
//
// Two modes:
//
//   - Ordinary: plain words, small numbers, two-element collections. A value
//     that a sanitizer or redaction rule must keep (it is not secret-shaped).
//   - Adversarial: strings that look like JSON null / numbers / escapes /
//     non-ASCII, the largest integer of each width, empty map keys, zero
//     elements inside collections. Still JSON round-trippable. With
//     Config.Cyclic, pointers, maps, slices and empty interfaces link back to
//     an ancestor (the value is then not marshalable; use it for walkers).
//
// Skipped (left zero): unexported fields, funcs, channels, complex numbers,
// unsafe pointers and non-empty interfaces (no concrete type is known).
//
// Typical use:
//
//	reflectfill.Each(reflect.TypeOf(Options{}), reflectfill.Config{}, func(f reflectfill.Field, p any) {
//	    // p is *Options with only field f populated
//	})
//	var o Options
//	reflectfill.FillPtr(&o, reflectfill.Config{Mode: reflectfill.Adversarial})
package reflectfill

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"reflect"
	"strings"
	"time"
)

// Mode selects the kind of value that is built.
type Mode int

const (
	// Ordinary builds plain values that every rule must keep.
	Ordinary Mode = iota
	// Adversarial builds boundary values that stay JSON round-trippable.
	Adversarial
)

// Config controls a fill. The zero value is Ordinary, depth 4.
type Config struct {
	Mode Mode
	// Seed varies which adversarial string is chosen; same seed, same value.
	Seed int64
	// MaxDepth is the nesting limit for recursive types (default 4). Below it
	// pointers, maps and slices stay nil.
	MaxDepth int
	// Cyclic (Adversarial only) makes recursive pointers, maps, slices and
	// empty interfaces point back at an ancestor instead of ending at MaxDepth.
	Cyclic bool
	// Skip, when it returns true for a struct field, leaves that field zero.
	// The path is the dotted Go field path, e.g. "Opts.Name".
	Skip func(path string, sf reflect.StructField) bool
}

// Field describes one settable field of a struct (embedded non-pointer structs
// are flattened, as encoding/json does).
type Field struct {
	// Path is the Go field name (for a promoted field, the field name only).
	Path string
	// Index is the reflect index path for FieldByIndex.
	Index []int
	Type  reflect.Type
	// JSONKey is the key encoding/json uses; empty when the field is tagged "-".
	JSONKey string
	// Tag is the raw json tag value.
	Tag string
	// OmitEmpty reports omitempty or omitzero in the json tag.
	OmitEmpty bool
}

// Fields lists the exported, settable fields of struct type t (a pointer type
// is dereferenced). It panics when t is not a struct: a misuse in a test.
func Fields(t reflect.Type) []Field {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("reflectfill.Fields: %s is not a struct type", t))
	}
	var out []Field
	collect(t, nil, &out)
	return out
}

func collect(t reflect.Type, prefix []int, out *[]Field) {
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		idx := append(append([]int(nil), prefix...), i)
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && sf.Tag.Get("json") == "" {
			collect(sf.Type, idx, out)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		tag := sf.Tag.Get("json")
		name, opts, _ := strings.Cut(tag, ",")
		f := Field{Path: sf.Name, Index: idx, Type: sf.Type, Tag: tag, JSONKey: name}
		if tag == "-" {
			f.JSONKey = ""
		} else if name == "" {
			f.JSONKey = sf.Name
		}
		f.OmitEmpty = strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,")
		*out = append(*out, f)
	}
}

// Fill returns a new value of type t.
func Fill(t reflect.Type, c Config) reflect.Value {
	b := newBuilder(c)
	v := reflect.New(t).Elem()
	b.fill(v, t.String(), 0)
	return v
}

// FillPtr populates *p in place. p must be a non-nil pointer.
func FillPtr(p any, c Config) {
	rv := reflect.ValueOf(p)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		panic(fmt.Sprintf("reflectfill.FillPtr: need a non-nil pointer, got %T", p))
	}
	b := newBuilder(c)
	b.fill(rv.Elem(), rv.Elem().Type().String(), 0)
}

// FillField populates only field f of the struct that p points to.
func FillField(p any, f Field, c Config) {
	rv := reflect.ValueOf(p)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("reflectfill.FillField: need a non-nil pointer to a struct, got %T", p))
	}
	fv := rv.Elem().FieldByIndex(f.Index)
	b := newBuilder(c)
	b.fill(fv, f.Path, 0)
}

// Each calls fn once per field of struct type t with a new *t in which only
// that field is populated. Fields skipped by Config.Skip are not reported.
func Each(t reflect.Type, c Config, fn func(f Field, p any)) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	for _, f := range Fields(t) {
		if c.Skip != nil && c.Skip(f.Path, t.FieldByIndex(f.Index)) {
			continue
		}
		p := reflect.New(t)
		FillField(p.Interface(), f, c)
		fn(f, p.Interface())
	}
}

type builder struct {
	c   Config
	max int
	// anc holds the container value currently being built, by type, so a
	// Cyclic fill can link back to it.
	anc map[reflect.Type]reflect.Value
}

func newBuilder(c Config) *builder {
	m := c.MaxDepth
	if m <= 0 {
		m = 4
	}
	return &builder{c: c, max: m, anc: map[reflect.Type]reflect.Value{}}
}

var (
	timeType    = reflect.TypeOf(time.Time{})
	numberType  = reflect.TypeOf(json.Number(""))
	rawMsgType  = reflect.TypeOf(json.RawMessage(nil))
	adversaries = []string{
		"", " ", "null", "0", "-0.5", "true", "{}", "[]",
		`quote " and back\slash`, "line\nbreak\ttab", "<tag>&amp;", "héllo 世界 \U0001F600",
		"  ", "  padded  ", "a.b.c", "key=value", "Basic plan",
	}
)

func (b *builder) word(path string) string {
	elem := path
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		elem = path[i+1:]
	}
	if b.c.Mode == Adversarial {
		h := fnv.New64a()
		_, _ = fmt.Fprintf(h, "%d|%s", b.c.Seed, path)
		return adversaries[h.Sum64()%uint64(len(adversaries))]
	}
	return "sample " + strings.ToLower(elem)
}

func (b *builder) adv() bool { return b.c.Mode == Adversarial }

func (b *builder) fill(v reflect.Value, path string, depth int) {
	if !v.CanSet() {
		return
	}
	t := v.Type()
	switch t {
	case timeType:
		ts := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
		if b.adv() {
			ts = time.Date(1999, 12, 31, 23, 59, 59, 123456789, time.UTC)
		}
		v.Set(reflect.ValueOf(ts))
		return
	case numberType:
		if b.adv() {
			v.SetString("12345678901234567890.5e-3")
		} else {
			v.SetString("12.5")
		}
		return
	case rawMsgType:
		if b.adv() {
			v.SetBytes([]byte(`{"a":[null,"",0],"b":{}}`))
		} else {
			v.SetBytes([]byte(`{"sample":"value"}`))
		}
		return
	}
	switch t.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString(b.word(path))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := int64(7)
		if b.adv() {
			n = 1<<(t.Bits()-1) - 1
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n := uint64(7)
		if b.adv() {
			n = 1<<t.Bits() - 1
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f := 1.5
		if b.adv() {
			f = 1e30
			if t.Kind() == reflect.Float64 {
				f = math.MaxFloat64 / 2
			}
		}
		v.SetFloat(f)
	case reflect.Struct:
		b.fillStruct(v, path, depth)
	case reflect.Pointer:
		b.fillPtr(v, t, path, depth)
	case reflect.Slice:
		b.fillSlice(v, t, path, depth)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			b.fill(v.Index(i), fmt.Sprintf("%s[%d]", path, i), depth+1)
		}
	case reflect.Map:
		b.fillMap(v, t, path, depth)
	case reflect.Interface:
		b.fillIface(v, t, path)
	default:
		// Func, Chan, Complex, UnsafePointer: left zero.
	}
}

func (b *builder) fillStruct(v reflect.Value, path string, depth int) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		fp := path + "." + sf.Name
		if b.c.Skip != nil && b.c.Skip(fp, sf) {
			continue
		}
		fv := v.Field(i)
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && !sf.IsExported() {
			// An embedded unexported struct: its exported fields are settable.
			b.fillStruct(fv, fp, depth)
			continue
		}
		b.fill(fv, fp, depth)
	}
}

func (b *builder) fillPtr(v reflect.Value, t reflect.Type, path string, depth int) {
	if a, ok := b.anc[t]; ok && b.c.Cyclic && b.adv() {
		v.Set(a)
		return
	}
	if depth >= b.max {
		return
	}
	p := reflect.New(t.Elem())
	b.anc[t] = p
	defer delete(b.anc, t)
	b.fill(p.Elem(), path, depth+1)
	v.Set(p)
}

func (b *builder) fillSlice(v reflect.Value, t reflect.Type, path string, depth int) {
	if t.Elem().Kind() == reflect.Uint8 {
		if b.adv() {
			v.SetBytes([]byte{0, 255, 'a'})
		} else {
			v.SetBytes([]byte("abc"))
		}
		return
	}
	if a, ok := b.anc[t]; ok && b.c.Cyclic && b.adv() {
		v.Set(a)
		return
	}
	if depth >= b.max {
		return
	}
	n := 2
	if b.adv() {
		n = 3
	}
	s := reflect.MakeSlice(t, n, n)
	b.anc[t] = s
	defer delete(b.anc, t)
	for i := 0; i < n; i++ {
		if b.adv() && i == n-1 && !b.c.Cyclic {
			continue // a zero element inside the collection
		}
		b.fill(s.Index(i), fmt.Sprintf("%s[%d]", path, i), depth+1)
	}
	v.Set(s)
}

func (b *builder) fillMap(v reflect.Value, t reflect.Type, path string, depth int) {
	if a, ok := b.anc[t]; ok && b.c.Cyclic && b.adv() {
		v.Set(a)
		return
	}
	if depth >= b.max {
		return
	}
	m := reflect.MakeMap(t)
	b.anc[t] = m
	defer delete(b.anc, t)
	suffixes := []string{"a", "b"}
	if b.adv() {
		suffixes = append(suffixes, "")
	}
	for i, sfx := range suffixes {
		k := reflect.New(t.Key()).Elem()
		switch t.Key().Kind() {
		case reflect.String:
			if b.adv() && sfx == "" {
				k.SetString("")
			} else {
				k.SetString("key-" + sfx)
			}
		default:
			b.fillKeyScalar(k, i+1)
		}
		if m.MapIndex(k).IsValid() {
			continue
		}
		e := reflect.New(t.Elem()).Elem()
		b.fill(e, path+"."+sfx, depth+1)
		m.SetMapIndex(k, e)
	}
	v.Set(m)
}

func (b *builder) fillKeyScalar(k reflect.Value, n int) {
	switch {
	case k.CanInt():
		k.SetInt(int64(n))
	case k.CanUint():
		k.SetUint(uint64(n))
	case k.Kind() == reflect.Bool:
		k.SetBool(n%2 == 1)
	}
}

func (b *builder) fillIface(v reflect.Value, t reflect.Type, path string) {
	if t.NumMethod() != 0 {
		return
	}
	if b.adv() {
		m := map[string]interface{}{
			"": "empty key", "null": nil, "empty": map[string]interface{}{},
			"list": []interface{}{nil, "", 0.0, []interface{}{}},
			"text": b.word(path),
		}
		if b.c.Cyclic {
			m["self"] = m
		}
		v.Set(reflect.ValueOf(m))
		return
	}
	v.Set(reflect.ValueOf(map[string]interface{}{
		"sample": "value", "count": float64(2), "flag": true,
		"list": []interface{}{"a", "b"},
	}))
}
