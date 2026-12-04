package jsonorder

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"runtime"
	"strconv"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// nonFiniteSentinelDepth bounds the copy's recursion (a pointer cycle, which
// encoding/json rejects anyway).
const nonFiniteSentinelDepth = 512

// nullNonFiniteViaSentinel is JSON.parse(JSON.stringify(value)) for a value
// whose NaN or ±Inf sits in a struct field (at any depth), which
// nullNonFinite cannot rebuild without reimplementing encoding/json's struct
// rules. It marshals a deep copy in which every non-finite float is replaced
// by a finite sentinel the encoded value does not otherwise hold, then
// decodes it and sets each sentinel number to nil, as JSON.stringify writes
// NaN and Infinity as null. Tags, omitempty, embedding and custom marshalers
// stay encoding/json's. ok is false when no sentinel fits or the value does
// not marshal for another reason.
func nullNonFiniteViaSentinel(value interface{}) (interface{}, bool) {
	for i := 0; i < 16; i++ {
		s := math.Ldexp(1+float64(i)/64, 101)
		replaced := 0
		cp, ok := replaceNonFinite(reflect.ValueOf(value), s, &replaced, 0)
		if !ok || replaced == 0 {
			return nil, false
		}
		data, err := jsonstr.StdMarshalRecovering(cp.Interface())
		if err != nil {
			return nil, false
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var tree interface{}
		if err := dec.Decode(&tree); err != nil {
			return nil, false
		}
		texts := sentinelTexts(s)
		found := 0
		out := nullSentinels(tree, texts, &found)
		if found == replaced {
			return out, true
		}
	}
	return nil, false
}

// sentinelTexts is the text encoding/json writes for s as a float64 and as a
// float32 (s is exact in both).
func sentinelTexts(s float64) map[string]bool {
	texts := map[string]bool{}
	if b, err := json.Marshal(s); err == nil {
		texts[string(b)] = true
	}
	if b, err := json.Marshal(float32(s)); err == nil {
		texts[string(b)] = true
	}
	return texts
}

// nullSentinels sets every number whose text is a sentinel text to nil
// (counting them) and turns the other numbers into float64, as
// json.Unmarshal into interface{} does.
func nullSentinels(v interface{}, texts map[string]bool, found *int) interface{} {
	switch x := v.(type) {
	case json.Number:
		if texts[string(x)] {
			*found++
			return nil
		}
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return nil
		}
		return f
	case map[string]interface{}:
		for k, e := range x {
			x[k] = nullSentinels(e, texts, found)
		}
		return x
	case []interface{}:
		for i, e := range x {
			x[i] = nullSentinels(e, texts, found)
		}
		return x
	}
	return v
}

// replaceNonFinite returns a deep copy of rv with every NaN / ±Inf float
// that encoding/json can reach (exported struct fields, map values, slice
// and array elements, pointer and interface targets) replaced by s, and
// counts the replacements. ok is false past the depth bound. A map, slice or
// pointer held from many places is copied once (cycleguard.Copies); the
// replacements counted for it are added at each place it is held, as the
// encoded copy repeats them there.
func replaceNonFinite(rv reflect.Value, s float64, n *int, depth int) (reflect.Value, bool) {
	w := &replaceWalk{s: s, copies: cycleguard.New().Copies()}
	out, _, ok := w.walk(rv, depth)
	runtime.KeepAlive(w.keep)
	*n += w.n
	return out, ok
}

type replaceInfo struct{ height, n int }

type replaceWalk struct {
	s      float64
	n      int
	copies *cycleguard.Copies
	info   map[cycleguard.Ref]replaceInfo
	// boxes: a struct or array value held by an interface is a heap box other
	// interfaces may hold too; the copy of one is made once (keep holds the
	// boxes so an address is not reused).
	boxes map[cycleguard.Ref]replaceBox
	keep  []any
}

type replaceBox struct {
	val reflect.Value
	replaceInfo
}

// satAdd adds without overflow (a count past 1<<30 only has to differ from the
// count of sentinels found).
func satAdd(a, b int) int {
	if a+b > 1<<30 || a+b < 0 {
		return 1 << 30
	}
	return a + b
}

// walk returns the copy of rv and its height (the most levels any value below
// it sits under it).
func (w *replaceWalk) walk(rv reflect.Value, depth int) (reflect.Value, int, bool) {
	if depth > nonFiniteSentinelDepth {
		return reflect.Value{}, 0, false
	}
	if !rv.IsValid() {
		return rv, 0, true
	}
	var key interface{}
	switch rv.Kind() {
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if rv.CanInterface() && !rv.IsNil() {
			key = rv.Interface()
			if got, ok := cycleguard.CopyOf[interface{}](w.copies, key); ok {
				ref, _ := cycleguard.RefOf(key)
				in := w.info[ref]
				if depth+in.height > nonFiniteSentinelDepth {
					return reflect.Value{}, 0, false
				}
				w.n = satAdd(w.n, in.n)
				return got.(reflect.Value), in.height, true
			}
		}
	}
	before := w.n
	out, h, ok := w.walkOne(rv, depth)
	if !ok {
		return reflect.Value{}, 0, false
	}
	if key != nil {
		c := w.copies.Len()
		cycleguard.RecordCopy[interface{}](w.copies, key, out)
		if w.copies.Len() > c {
			if ref, ok := cycleguard.RefOf(key); ok {
				if w.info == nil {
					w.info = map[cycleguard.Ref]replaceInfo{}
				}
				w.info[ref] = replaceInfo{h, w.n - before}
			}
		}
	}
	return out, h, true
}

func (w *replaceWalk) walkOne(rv reflect.Value, depth int) (reflect.Value, int, bool) {
	s := w.s
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		if f := rv.Float(); math.IsNaN(f) || math.IsInf(f, 0) {
			w.n = satAdd(w.n, 1)
			out := reflect.New(rv.Type()).Elem()
			out.SetFloat(s)
			return out, 0, true
		}
		return rv, 0, true
	case reflect.Pointer:
		if rv.IsNil() {
			return rv, 0, true
		}
		elem, h, ok := w.walk(rv.Elem(), depth+1)
		if !ok {
			return reflect.Value{}, 0, false
		}
		out := reflect.New(rv.Type().Elem())
		out.Elem().Set(elem)
		return out, h + 1, true
	case reflect.Interface:
		if rv.IsNil() {
			return rv, 0, true
		}
		ref, boxed, isBox := cycleguard.BoxIdentity(rv)
		if isBox {
			if b, ok := w.boxes[ref]; ok {
				if depth+b.height > nonFiniteSentinelDepth {
					return reflect.Value{}, 0, false
				}
				w.n = satAdd(w.n, b.n)
				// the memoized copy has the interface type of the first place that held
				// the box; this place may have another (any, then a non-empty interface
				// converted from it shares the box), so it is stored as the dynamic value
				if b.val.Type() != rv.Type() {
					conv := reflect.New(rv.Type()).Elem()
					conv.Set(b.val.Elem())
					return conv, b.height, true
				}
				return b.val, b.height, true
			}
		}
		before := w.n
		elem, h, ok := w.walk(rv.Elem(), depth+1)
		if !ok {
			return reflect.Value{}, 0, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(elem)
		if isBox {
			if w.boxes == nil {
				w.boxes = map[cycleguard.Ref]replaceBox{}
			}
			w.boxes[ref] = replaceBox{out, replaceInfo{h + 1, w.n - before}}
			w.keep = append(w.keep, boxed)
		}
		return out, h + 1, true
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		height := 0
		for i := 0; i < rv.NumField(); i++ {
			f := out.Field(i)
			if !f.CanSet() {
				continue
			}
			v, h, ok := w.walk(rv.Field(i), depth+1)
			if !ok {
				return reflect.Value{}, 0, false
			}
			f.Set(v)
			height = max(height, h+1)
		}
		return out, height, true
	case reflect.Map:
		if rv.IsNil() {
			return rv, 0, true
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		height := 0
		iter := rv.MapRange()
		for iter.Next() {
			v, h, ok := w.walk(iter.Value(), depth+1)
			if !ok {
				return reflect.Value{}, 0, false
			}
			out.SetMapIndex(iter.Key(), v)
			height = max(height, h+1)
		}
		return out, height, true
	case reflect.Slice:
		if rv.IsNil() || rv.Type().Elem().Kind() == reflect.Uint8 {
			return rv, 0, true
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		height := 0
		for i := 0; i < rv.Len(); i++ {
			v, h, ok := w.walk(rv.Index(i), depth+1)
			if !ok {
				return reflect.Value{}, 0, false
			}
			out.Index(i).Set(v)
			height = max(height, h+1)
		}
		return out, height, true
	case reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return rv, 0, true
		}
		out := reflect.New(rv.Type()).Elem()
		height := 0
		for i := 0; i < rv.Len(); i++ {
			v, h, ok := w.walk(rv.Index(i), depth+1)
			if !ok {
				return reflect.Value{}, 0, false
			}
			out.Index(i).Set(v)
			height = max(height, h+1)
		}
		return out, height, true
	}
	return rv, 0, true
}
