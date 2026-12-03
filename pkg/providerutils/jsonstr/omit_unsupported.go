package jsonstr

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// StdMarshalOmittingUnsupported is encoding/json's Marshal (HTML characters
// escaped, a non-finite number is an error) with the JavaScript JSON.stringify
// treatment of a value JSON cannot hold: a func or chan map member or struct
// field is omitted, and as a slice or array element (or behind a pointer or
// interface in either place) it becomes null. A typed nil func or chan is the
// same. A func or chan as the whole value is an error, as is a value that
// contains itself or is nested past cycleguard.MaxDepth, a complex number,
// a map key that cannot be a key, and a panic of a value's own MarshalJSON /
// MarshalText (a *MarshalPanicError). Everything else is encoding/json's:
// struct tags (name, omitempty, omitzero, string, "-"), embedded fields and
// their dominance rules, json.Marshaler and encoding.TextMarshaler (a value
// with its own marshaler is encoded by it), sorted map keys. The value is
// never modified. A value whose type holds no func, chan or interface is
// encoded by json.Marshal itself.
//
// It exists for readers of provider OPTIONS, where one unencodable member
// must not discard the other options. Tool results and tool inputs keep the
// error: use StdMarshalRecovering there.
func StdMarshalOmittingUnsupported(v interface{}) ([]byte, error) {
	return recovering(marshalOmitting, v)
}

// ErrSharedValueTooLarge is the error for a value whose JSON form repeats shared
// containers (more than cycleguard.WorkLimit values inside them).
var ErrSharedValueTooLarge = errors.New("value is too large: its JSON form repeats shared containers")

func marshalOmitting(v interface{}) ([]byte, error) {
	if err := cycleguard.Check(v); err != nil {
		return nil, err
	}
	// A value that holds one container through many paths has a JSON text of
	// 2^k bytes: count it first (linear in the distinct containers) and fail
	// closed instead of encoding it.
	if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
		return nil, ErrSharedValueTooLarge
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return []byte("null"), nil
	}
	if !holdsFuncOrChan(rv) {
		// Nothing to omit: the result is encoding/json's by construction.
		return json.Marshal(v)
	}
	var buf bytes.Buffer
	omit, err := omitEncode(&buf, rv)
	if err != nil {
		return nil, err
	}
	if omit {
		return nil, &json.UnsupportedTypeError{Type: rv.Type()}
	}
	return buf.Bytes(), nil
}

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

func hasMarshaler(t reflect.Type) bool {
	return t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType)
}

// delegate encodes v with encoding/json (v is a leaf for this walk).
//
// An addressable v is handed over as its address: encoding/json calls a
// pointer-receiver marshaler of v, or of any value below v, only when it
// reaches the value through a pointer (a field of a struct behind a pointer,
// an element of a slice or of an array behind a pointer), and json.Marshal of
// a copy would lose that.
func delegate(buf *bytes.Buffer, v reflect.Value) error {
	if v.CanAddr() && v.CanInterface() {
		v = v.Addr()
	}
	b, err := json.Marshal(v.Interface())
	if err != nil {
		return err
	}
	buf.Write(b)
	return nil
}

// holdsFuncOrChan reports whether v holds a func or chan at a position
// encoding/json would encode (below a marshaler it never looks). The walk is
// type-guided (needsWalk), so a slice, map or struct of plain types costs
// O(1). A value without one is encoded by json.Marshal itself.
func holdsFuncOrChan(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Func, reflect.Chan:
		return true
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() || hasMarshaler(v.Type()) {
			return false
		}
		return holdsFuncOrChan(v.Elem())
	case reflect.Slice, reflect.Array:
		if !needsWalk(v.Type().Elem(), v.Kind() == reflect.Slice || v.CanAddr()) {
			return false
		}
		for i := 0; i < v.Len(); i++ {
			if holdsFuncOrChan(v.Index(i)) {
				return true
			}
		}
	case reflect.Map:
		if !needsWalk(v.Type().Elem(), false) {
			return false
		}
		for it := v.MapRange(); it.Next(); {
			if holdsFuncOrChan(it.Value()) {
				return true
			}
		}
	case reflect.Struct:
		if !needsWalk(v.Type(), v.CanAddr()) {
			return false
		}
	fields:
		for _, f := range structFields(v.Type()) {
			fv := v
			for i, x := range f.index {
				if i > 0 && fv.Kind() == reflect.Pointer {
					if fv.IsNil() {
						continue fields
					}
					fv = fv.Elem()
				}
				fv = fv.Field(x)
			}
			if holdsFuncOrChan(fv) {
				return true
			}
		}
	}
	return false
}

// needsWalkKey is a type and whether its value is addressable: encoding/json
// calls a pointer-receiver marshaler only of an addressable value, and walks
// the fields of a non-addressable one (where a func member must be omitted).
type needsWalkKey struct {
	t    reflect.Type
	addr bool
}

var needsWalkCache sync.Map // needsWalkKey -> bool

// needsWalk reports whether a value of type t can hold, below a marshaler, a
// func, chan or interface (whose dynamic value may be one). addr says whether
// the value is addressable (a pointer-receiver marshaler then owns it).
func needsWalk(t reflect.Type, addr bool) bool {
	key := needsWalkKey{t, addr}
	if c, ok := needsWalkCache.Load(key); ok {
		return c.(bool)
	}
	r := computeNeedsWalk(t, addr, map[needsWalkKey]bool{})
	needsWalkCache.Store(key, r)
	return r
}

func computeNeedsWalk(t reflect.Type, addr bool, seen map[needsWalkKey]bool) bool {
	key := needsWalkKey{t, addr}
	if seen[key] {
		return false
	}
	seen[key] = true
	if hasMarshaler(t) || (addr && hasMarshaler(reflect.PointerTo(t))) {
		return false
	}
	switch t.Kind() {
	case reflect.Func, reflect.Chan, reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice:
		return computeNeedsWalk(t.Elem(), true, seen)
	case reflect.Array:
		return computeNeedsWalk(t.Elem(), addr, seen)
	case reflect.Map:
		return computeNeedsWalk(t.Elem(), false, seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Tag.Get("json") == "-" {
				continue
			}
			if !f.IsExported() && (!f.Anonymous || !isStructOrPointerToStruct(f.Type)) {
				continue
			}
			if computeNeedsWalk(f.Type, addr, seen) {
				return true
			}
		}
	}
	return false
}

// isStructOrPointerToStruct reports whether t is a struct or a pointer to one:
// the types of an embedded field whose exported fields encoding/json promotes
// even when the embedded type itself is unexported.
func isStructOrPointerToStruct(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// omitEncode writes v; omit is true (nothing written) for a func or chan.
func omitEncode(buf *bytes.Buffer, v reflect.Value) (omit bool, err error) {
	if !v.IsValid() {
		buf.WriteString("null")
		return false, nil
	}
	t := v.Type()
	switch v.Kind() {
	case reflect.Func, reflect.Chan:
		return true, nil
	case reflect.Interface, reflect.Pointer:
		if hasMarshaler(t) {
			if v.IsNil() {
				buf.WriteString("null")
				return false, nil
			}
			return false, delegate(buf, v)
		}
		if v.IsNil() {
			buf.WriteString("null")
			return false, nil
		}
		return omitEncode(buf, v.Elem())
	}
	// A value reached through an unexported embedded struct cannot be handed
	// to encoding/json as an interface; its exported fields are walked here.
	if !needsWalk(t, v.CanAddr()) && (v.CanInterface() || v.Kind() != reflect.Struct) {
		return false, delegate(buf, v)
	}
	switch v.Kind() {
	case reflect.Map:
		if !mapKeyKindOK(t.Key()) {
			// encoding/json fails on the type, whether the map is nil or not.
			return false, &json.UnsupportedTypeError{Type: t}
		}
		if v.IsNil() {
			buf.WriteString("null")
			return false, nil
		}
		return false, encodeMap(buf, v)
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			buf.WriteString("null")
			return false, nil
		}
		buf.WriteByte('[')
		for i := 0; i < v.Len(); i++ {
			if i > 0 {
				buf.WriteByte(',')
			}
			o, err := omitEncode(buf, v.Index(i))
			if err != nil {
				return false, err
			}
			if o {
				buf.WriteString("null")
			}
		}
		buf.WriteByte(']')
		return false, nil
	case reflect.Struct:
		return false, encodeStruct(buf, v)
	}
	return false, delegate(buf, v)
}

// mapKeyKindOK reports whether encoding/json can use a map key of type k.
func mapKeyKindOK(k reflect.Type) bool {
	switch k.Kind() {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return k.Implements(textMarshalerType)
}

func mapKeyString(k reflect.Value) (string, error) {
	switch {
	case k.Kind() == reflect.String:
		return k.String(), nil
	case k.Type().Implements(textMarshalerType):
		if k.Kind() == reflect.Pointer && k.IsNil() {
			return "", nil
		}
		b, err := k.Interface().(encoding.TextMarshaler).MarshalText()
		return string(b), err
	}
	switch k.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10), nil
	}
	return "", &json.UnsupportedTypeError{Type: k.Type()}
}

func encodeMap(buf *bytes.Buffer, v reflect.Value) error {
	type member struct {
		key string
		val reflect.Value
	}
	members := make([]member, 0, v.Len())
	it := v.MapRange()
	for it.Next() {
		ks, err := mapKeyString(it.Key())
		if err != nil {
			return err
		}
		members = append(members, member{ks, it.Value()})
	}
	sort.Slice(members, func(i, j int) bool { return members[i].key < members[j].key })
	buf.WriteByte('{')
	first := true
	for _, m := range members {
		// The member is written in place and cut off again when it turns out
		// to be omitted: encoding into a buffer per member and copying it up
		// cost a copy of the whole subtree per level (quadratic in depth: a
		// 10,000-level chain took seconds).
		mark := buf.Len()
		if !first {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(m.key)
		buf.Write(kb)
		buf.WriteByte(':')
		omit, err := omitEncode(buf, m.val)
		if err != nil {
			return err
		}
		if omit {
			buf.Truncate(mark)
			continue
		}
		first = false
	}
	buf.WriteByte('}')
	return nil
}

type fieldInfo struct {
	name      string
	index     []int
	omitEmpty bool
	omitZero  bool
	quoted    bool
}

var structFieldsCache sync.Map // reflect.Type -> []fieldInfo

// structFields resolves the JSON fields of t the way encoding/json does:
// promoted fields of an embedded struct without a name tag, "-" and
// unexported fields skipped, the shallowest field of a name (a tagged one on a
// tie, else none) wins, in index order.
func structFields(t reflect.Type) []fieldInfo {
	if c, ok := structFieldsCache.Load(t); ok {
		return c.([]fieldInfo)
	}
	byName := map[string][]fieldInfo{}
	tagged := map[string]map[int]bool{}
	for _, f := range jsonCandidateFields(t, nil, map[reflect.Type]bool{t: true}) {
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if !isValidTag(name) {
			name = "" // encoding/json ignores a name it cannot use
		}
		if f.Anonymous {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if name == "" && ft.Kind() == reflect.Struct {
				continue // its fields are listed on their own
			}
			if !f.IsExported() && ft.Kind() != reflect.Struct {
				continue
			}
		} else if !f.IsExported() {
			continue
		}
		info := fieldInfo{name: name, index: f.Index}
		hadName := name != ""
		if info.name == "" {
			info.name = f.Name
		}
		for _, o := range strings.Split(opts, ",") {
			switch o {
			case "omitempty":
				info.omitEmpty = true
			case "omitzero":
				info.omitZero = true
			case "string":
				qt := f.Type
				if qt.Name() == "" && qt.Kind() == reflect.Pointer {
					qt = qt.Elem() // encoding/json follows an unnamed pointer type only
				}
				switch qt.Kind() {
				case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
					reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
					reflect.Float32, reflect.Float64, reflect.String:
					info.quoted = true
				}
			}
		}
		byName[info.name] = append(byName[info.name], info)
		if hadName {
			if tagged[info.name] == nil {
				tagged[info.name] = map[int]bool{}
			}
			tagged[info.name][len(byName[info.name])-1] = true
		}
	}
	var out []fieldInfo
	for name, fs := range byName {
		minDepth := len(fs[0].index)
		for _, f := range fs {
			if len(f.index) < minDepth {
				minDepth = len(f.index)
			}
		}
		var cands []int
		for i, f := range fs {
			if len(f.index) == minDepth {
				cands = append(cands, i)
			}
		}
		if len(cands) > 1 {
			var tc []int
			for _, i := range cands {
				if tagged[name][i] {
					tc = append(tc, i)
				}
			}
			if len(tc) != 1 {
				continue
			}
			cands = tc
		}
		out = append(out, fs[cands[0]])
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].index, out[j].index
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	structFieldsCache.Store(t, out)
	return out
}

// jsonCandidateFields lists every field of t and of the structs embedded in it
// at any depth, each with its full index. Unlike reflect.VisibleFields it does
// not drop a promoted field because a shallower field has the same Go name:
// encoding/json decides by JSON name, and structFields does the same.
func jsonCandidateFields(t reflect.Type, prefix []int, onPath map[reflect.Type]bool) []reflect.StructField {
	var out []reflect.StructField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		f.Index = append(append([]int(nil), prefix...), i)
		out = append(out, f)
		if !f.Anonymous || f.Tag.Get("json") == "-" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() != reflect.Struct || onPath[ft] {
			continue
		}
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); isValidTag(name) {
			continue
		}
		onPath[ft] = true
		out = append(out, jsonCandidateFields(ft, f.Index, onPath)...)
		delete(onPath, ft)
	}
	return out
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

type isZeroer interface{ IsZero() bool }

var isZeroerType = reflect.TypeFor[isZeroer]()

// isZeroValue is encoding/json's omitzero test: the field type's IsZero
// method (on the value, or on its address for a value type whose pointer has
// the method), else reflect.Value.IsZero.
func isZeroValue(v reflect.Value) bool {
	t := v.Type()
	switch {
	case t.Kind() == reflect.Interface && t.Implements(isZeroerType):
		return v.IsNil() || (v.Elem().Kind() == reflect.Pointer && v.Elem().IsNil()) || v.Interface().(isZeroer).IsZero()
	case t.Kind() == reflect.Pointer && t.Implements(isZeroerType):
		return v.IsNil() || v.Interface().(isZeroer).IsZero()
	case t.Implements(isZeroerType):
		return v.Interface().(isZeroer).IsZero()
	case reflect.PointerTo(t).Implements(isZeroerType):
		if !v.CanAddr() {
			v2 := reflect.New(t).Elem()
			v2.Set(v)
			v = v2
		}
		return v.Addr().Interface().(isZeroer).IsZero()
	}
	return v.IsZero()
}

// isValidTag is encoding/json's test of a struct tag name.
func isValidTag(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c):
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			return false
		}
	}
	return true
}

// marshalerOwnsValue reports whether encoding/json encodes fv with the type's
// own marshaler, which ignores the ",string" option (the value is not quoted
// again): a marshaler on the type, or on a pointer receiver of an addressable
// field.
func marshalerOwnsValue(fv reflect.Value) bool {
	t := fv.Type()
	if hasMarshaler(t) {
		return true
	}
	return t.Kind() != reflect.Pointer && fv.CanAddr() && hasMarshaler(reflect.PointerTo(t))
}

func encodeStruct(buf *bytes.Buffer, v reflect.Value) error {
	buf.WriteByte('{')
	first := true
fields:
	for _, f := range structFields(v.Type()) {
		fv := v
		for i, x := range f.index {
			if i > 0 && fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					continue fields
				}
				fv = fv.Elem()
			}
			fv = fv.Field(x)
		}
		if f.omitEmpty && isEmptyValue(fv) {
			continue
		}
		if f.omitZero && isZeroValue(fv) {
			continue
		}
		// Written in place, cut off again when omitted (see encodeMap).
		mark := buf.Len()
		if !first {
			buf.WriteByte(',')
		}
		nb, _ := json.Marshal(f.name)
		buf.Write(nb)
		buf.WriteByte(':')
		valStart := buf.Len()
		omit, err := omitEncode(buf, fv)
		if err != nil {
			return err
		}
		if omit {
			buf.Truncate(mark)
			continue
		}
		if f.quoted && !marshalerOwnsValue(fv) {
			// ",string" applies to scalar leaves only: the value is short.
			val := append([]byte(nil), buf.Bytes()[valStart:]...)
			buf.Truncate(valStart)
			qv := fv
			if qv.Kind() == reflect.Pointer && !qv.IsNil() {
				qv = qv.Elem()
			}
			switch {
			case fv.Kind() == reflect.Pointer && fv.IsNil():
				// a nil pointer stays null
			case qv.Kind() == reflect.String:
				val, _ = json.Marshal(string(val))
			default:
				val = append(append([]byte{'"'}, val...), '"')
			}
			buf.Write(val)
		}
		first = false
	}
	buf.WriteByte('}')
	return nil
}
