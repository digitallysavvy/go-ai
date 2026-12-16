package providerutils

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// OptionCheck validates one provider-option value, the way a zod schema member
// does. path names the value in the error text (for example "logitBias").
type OptionCheck func(path string, v interface{}) error

// OptionSchema maps option names to their checks. Like z.object, unknown keys
// pass; every declared key is optional, but an explicit null fails (zod's
// .optional() accepts undefined, not null).
type OptionSchema map[string]OptionCheck

// ParseProviderOptions mirrors TS parseProviderOptions' validation: when
// providerOptions[provider] is absent or null it returns (nil, nil); when it is
// present but not an object or any declared member fails its check it returns an
// InvalidArgumentError ("invalid <provider> provider options") whose Cause
// lists the failing members. The validated object is returned for the caller to
// read.
func ParseProviderOptions(provider string, providerOptions map[string]interface{}, schema OptionSchema) (map[string]interface{}, error) {
	raw, ok := providerOptions[provider]
	if !ok || raw == nil {
		return nil, nil
	}
	if isTypedNil(raw) {
		// A typed nil pointer, map or slice (for example (*Options)(nil))
		// is absent, like an untyped nil (TS undefined).
		return nil, nil
	}
	if err := CheckOptionCycle(provider, raw); err != nil {
		return nil, err
	}
	obj, isObj := asOptionObject(raw)
	if !isObj {
		return nil, optionsError(provider, fmt.Errorf("invalid input: expected object, received %s", describeOptionValue(raw)))
	}
	// A func or chan member is omitted (as JSON.stringify omits it): the
	// schema checks and the caller read the same view that is sent.
	obj, _ = omitUnsupportedMembers(obj, 0).(map[string]interface{})
	// The checks read the JSON form of the members (a json.Number, a pointer to
	// a number, a named numeric type or a marshaler is the number it encodes
	// to), as the TS options are JSON values and as v0.5.3's encode-and-decode
	// round trip did. A value JSON cannot hold is checked as it is.
	view := optionJSONView(obj)
	keys := make([]string, 0, len(schema))
	for k := range schema {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var problems []string
	for _, k := range keys {
		v, present := view[k]
		if !present {
			continue
		}
		if err := schema[k](k, v); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return nil, optionsError(provider, fmt.Errorf("%s", strings.Join(problems, "; ")))
	}
	return obj, nil
}

// optionJSONView is obj with every member replaced by the value its JSON form
// decodes to. When the object as a whole cannot be encoded (one member holds a
// NaN, a failing marshaler), each member is read on its own, so that a member
// that can be encoded is checked as it is sent; the one that cannot is checked
// as it is.
func optionJSONView(obj map[string]interface{}) map[string]interface{} {
	if encoded, err := jsonstr.StdMarshalOmittingUnsupported(obj); err == nil {
		var decoded map[string]interface{}
		if json.Unmarshal(encoded, &decoded) == nil {
			return decoded
		}
	}
	view := make(map[string]interface{}, len(obj))
	for k, v := range obj {
		view[k] = v
		if encoded, err := jsonstr.StdMarshalOmittingUnsupported(v); err == nil {
			var decoded interface{}
			if json.Unmarshal(encoded, &decoded) == nil {
				view[k] = decoded
			}
		}
	}
	return view
}

func optionsError(provider string, cause error) error {
	return providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid %s provider options", provider), cause)
}

func asOptionObject(v interface{}) (map[string]interface{}, bool) {
	if m, ok := v.(map[string]interface{}); ok {
		return withoutTypedNil(m), true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
		out := make(map[string]interface{}, rv.Len())
		for _, key := range rv.MapKeys() {
			member := rv.MapIndex(key).Interface()
			if isTypedNil(member) {
				continue
			}
			out[key.String()] = member
		}
		return out, true
	}
	// A typed option struct (or a pointer to one), such as a provider's
	// exported *Options type, is read through its JSON form: its json tags
	// are the TS option keys, so it validates like the TS options object.
	// A nil pointer, map or slice field is unset (absent), not null.
	if m, ok := structOptionObject(v); ok {
		return m, true
	}
	return nil, false
}

// maxOptionPointerChain bounds the pointers followed in a row: a pointer type
// that points at itself (type P *P; p = &p) would otherwise loop forever.
const maxOptionPointerChain = 1000

// isTypedNil reports a nil pointer, map, slice, func or chan held in an
// interface (for example (*Options)(nil)). Go has no undefined: such a value
// means the option is not set, like TS undefined. An untyped nil stays an
// explicit null.
func isTypedNil(v interface{}) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// isFuncOrChan reports a func or chan value (typed nil included).
func isFuncOrChan(v interface{}) bool {
	if v == nil {
		return false
	}
	k := reflect.TypeOf(v).Kind()
	return k == reflect.Func || k == reflect.Chan
}

// omitUnsupportedMembers returns v with the func and chan members of every
// map[string]interface{} in it left out and the ones of every []interface{}
// turned into nil (JSON.stringify: omitted in an object, null in an array).
// It copies a container only when it has to; the caller's values are never
// modified. Other value types are returned as they are (the marshal that
// follows omits what it cannot encode in them).
func omitUnsupportedMembers(v interface{}, depth int) interface{} {
	if depth > maxOptionCleanDepth {
		return v
	}
	switch c := v.(type) {
	case map[string]interface{}:
		var out map[string]interface{}
		for k, member := range c {
			if isFuncOrChan(member) {
				if out == nil {
					out = make(map[string]interface{}, len(c))
					for k2, v2 := range c {
						out[k2] = v2
					}
				}
				delete(out, k)
				continue
			}
			if nested := omitUnsupportedMembers(member, depth+1); !sameContainer(nested, member) {
				if out == nil {
					out = make(map[string]interface{}, len(c))
					for k2, v2 := range c {
						out[k2] = v2
					}
				}
				out[k] = nested
			}
		}
		if out == nil {
			return c
		}
		return out
	case []interface{}:
		var out []interface{}
		for i, member := range c {
			var nested interface{} // a func or chan element is null
			if !isFuncOrChan(member) {
				nested = omitUnsupportedMembers(member, depth+1)
			}
			if !sameContainer(nested, member) {
				if out == nil {
					out = append([]interface{}(nil), c...)
				}
				out[i] = nested
			}
		}
		if out == nil {
			return c
		}
		return out
	}
	return v
}

// sameContainer reports whether a and b are the same map or slice (or are
// both not containers and equal by identity of kind): omitUnsupportedMembers
// returns its input itself when nothing was omitted.
func sameContainer(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		return ok && reflect.ValueOf(x).Pointer() == reflect.ValueOf(y).Pointer()
	case []interface{}:
		y, ok := b.([]interface{})
		return ok && len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
	}
	return a == nil && b == nil || isComparableSame(a, b)
}

func isComparableSame(a, b interface{}) bool {
	defer func() { _ = recover() }()
	return a == b
}

// withoutTypedNil returns m, or a copy without the members that are typed nil
// values (absent options).
func withoutTypedNil(m map[string]interface{}) map[string]interface{} {
	found := false
	for _, member := range m {
		if isTypedNil(member) {
			found = true
			break
		}
	}
	if !found {
		return m
	}
	out := make(map[string]interface{}, len(m))
	for k, member := range m {
		if !isTypedNil(member) {
			out[k] = member
		}
	}
	return out
}

var jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

func marshalsItself(t reflect.Type) bool {
	return t.Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(jsonMarshalerType)
}

// structOptionObject reads a typed option struct (or non-nil pointer to one)
// through its JSON form, with the keys of nil pointer, map and slice fields
// removed (an unset field is absent, not null).
func structOptionObject(v interface{}) (map[string]interface{}, bool) {
	rv := reflect.ValueOf(v)
	for n := 0; rv.Kind() == reflect.Pointer && !rv.IsNil(); n++ {
		if n >= maxOptionPointerChain {
			return nil, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, false
	}
	raw, err := marshalRecovering(v)
	if err != nil {
		return nil, false
	}
	var out map[string]interface{}
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return nil, false
	}
	if !marshalsItself(rv.Type()) {
		pruneNilFields(rv, out)
	}
	return out, true
}

// pruneNilFields deletes from m (the JSON object of struct value rv) the keys
// of fields holding a nil pointer, map or slice, and recurses into non-nil
// struct fields.
func pruneNilFields(rv reflect.Value, m map[string]interface{}) {
	for n := 0; rv.Kind() == reflect.Pointer; n++ {
		if rv.IsNil() || n >= maxOptionPointerChain {
			return
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return
	}
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		tag := sf.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		fv := rv.Field(i)
		ft := sf.Type
		if sf.Anonymous && name == "" && (ft.Kind() == reflect.Struct || ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct) {
			pruneNilFields(fv, m)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		if isUnsetValue(fv) {
			if member, present := m[name]; present && member == nil {
				delete(m, name)
			}
			continue
		}
		if !marshalsItself(ft) {
			pruneNilValue(fv, m[name])
		}
	}
}

// pruneNilValue walks the value rv next to its decoded JSON form j and prunes
// nil pointer, map and slice fields of every struct reached through pointers,
// interfaces, slices, arrays and string-keyed maps (an array element cannot be
// absent, so a nil element stays null).
func pruneNilValue(rv reflect.Value, j interface{}) {
	for n := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; n++ {
		if rv.IsNil() || n >= maxOptionPointerChain {
			return
		}
		if marshalsItself(rv.Type()) {
			return
		}
		rv = rv.Elem()
	}
	if marshalsItself(rv.Type()) {
		return
	}
	switch rv.Kind() {
	case reflect.Struct:
		if nested, ok := j.(map[string]interface{}); ok {
			pruneNilFields(rv, nested)
		}
	case reflect.Slice, reflect.Array:
		list, ok := j.([]interface{})
		if !ok || len(list) != rv.Len() {
			return
		}
		for i := range list {
			pruneNilValue(rv.Index(i), list[i])
		}
	case reflect.Map:
		obj, ok := j.(map[string]interface{})
		if !ok || rv.Type().Key().Kind() != reflect.String {
			return
		}
		for _, key := range rv.MapKeys() {
			member, present := obj[key.String()]
			if !present {
				continue
			}
			if mv := rv.MapIndex(key); member == nil && isUnsetValue(mv) {
				delete(obj, key.String())
			} else {
				pruneNilValue(mv, member)
			}
		}
	}
}

// isUnsetValue reports a nil pointer, map or slice, or an interface holding
// one (an unset option). An interface holding nothing is an explicit null.
func isUnsetValue(v reflect.Value) bool {
	for v.Kind() == reflect.Interface {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		return v.IsNil()
	}
	return false
}

// cleanOptionValue returns v with typed nil values dropped (ok false: the
// value itself is absent), typed option structs replaced by their pruned JSON
// object, and maps and []interface{} cleaned recursively. An untyped nil stays
// (explicit null).
func cleanOptionValue(v interface{}) (interface{}, bool) {
	c := optionCleaner{active: map[optionPathKey]bool{}}
	return c.clean(v, 0)
}

// maxOptionCleanDepth bounds the recursion of cleanOptionValue; deeper values
// are returned as they are (json.Marshal then reports what it cannot encode).
const maxOptionCleanDepth = 10000

// optionCleaner is the state of one cleanOptionValue walk: the maps and slices
// on the current path, so a self-referencing value (which json.Marshal
// rejects with an error) is left as it is instead of recursing forever.
type optionCleaner struct {
	active map[optionPathKey]bool
	// path is the keys and indexes from the walk's root to the value being
	// cleaned; cycle is that path at the first self-reference met ("" at the
	// root), cycled whether one was met. The cleaner still leaves a cyclic
	// value as it is: json.Marshal reports it, and checkOptionCycle turns it
	// into an error naming the path.
	path   []string
	cycle  string
	cycled bool
}

// recordCycle remembers the path of the first self-reference.
func (c *optionCleaner) recordCycle() {
	if c.cycled {
		return
	}
	c.cycled = true
	var b strings.Builder
	for i, seg := range c.path {
		if i > 0 && !strings.HasPrefix(seg, "[") {
			b.WriteByte('.')
		}
		b.WriteString(seg)
	}
	c.cycle = b.String()
}

// descend runs clean on a member under key (an object key, or an array index
// written "[i]") with the key on the path.
func (c *optionCleaner) descend(key string, member interface{}, depth int) (interface{}, bool) {
	c.path = append(c.path, key)
	defer func() { c.path = c.path[:len(c.path)-1] }()
	return c.clean(member, depth+1)
}

// optionPathKey identifies a map or slice value on the current path. A
// sub-slice shares its parent's first element address, so the address alone
// would report a shorter slice inside its parent as a cycle; the length and
// the type tell them apart (a real cycle repeats all three).
type optionPathKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

// enter marks the map or slice rv as on the current path. ok is false when it
// already is (a cycle); leave undoes a successful enter.
func (c *optionCleaner) enter(rv reflect.Value) (id optionPathKey, ok bool) {
	if (rv.Kind() != reflect.Map && rv.Kind() != reflect.Slice) || rv.Len() == 0 {
		return optionPathKey{}, true
	}
	id = optionPathKey{ptr: rv.Pointer(), len: rv.Len(), typ: rv.Type()}
	if c.active[id] {
		return optionPathKey{}, false
	}
	c.active[id] = true
	return id, true
}

func (c *optionCleaner) leave(id optionPathKey) {
	if id.ptr != 0 {
		delete(c.active, id)
	}
}

func (c *optionCleaner) clean(v interface{}, depth int) (interface{}, bool) {
	if v == nil {
		return nil, true
	}
	if isTypedNil(v) {
		return nil, false
	}
	if isFuncOrChan(v) {
		return nil, false // omitted from an object, null in an array
	}
	if depth > maxOptionCleanDepth {
		return v, true
	}
	switch t := v.(type) {
	case map[string]interface{}:
		id, ok := c.enter(reflect.ValueOf(t))
		if !ok {
			c.recordCycle()
			return v, true
		}
		defer c.leave(id)
		out := make(map[string]interface{}, len(t))
		for k, member := range t {
			if cleaned, keep := c.descend(k, member, depth); keep {
				out[k] = cleaned
			}
		}
		return out, true
	case []interface{}:
		id, ok := c.enter(reflect.ValueOf(t))
		if !ok {
			c.recordCycle()
			return v, true
		}
		defer c.leave(id)
		out := make([]interface{}, len(t))
		for i, member := range t {
			// An array element cannot be absent: a typed nil is null.
			out[i], _ = c.descend("["+strconv.Itoa(i)+"]", member, depth)
		}
		return out, true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		// A typed slice of structs, pointers or maps: clean each element.
		if em := rv.Type().Elem().Kind(); (em == reflect.Struct || em == reflect.Pointer || em == reflect.Interface || em == reflect.Map || em == reflect.Slice || em == reflect.Array) && !marshalsItself(rv.Type()) {
			id, ok := c.enter(rv)
			if !ok {
				c.recordCycle()
				return v, true
			}
			defer c.leave(id)
			out := make([]interface{}, rv.Len())
			for i := range out {
				out[i], _ = c.descend("["+strconv.Itoa(i)+"]", rv.Index(i).Interface(), depth)
			}
			return out, true
		}
	case reflect.Struct, reflect.Pointer:
		// json.Marshal rejects a cyclic struct before it is pruned.
		if m, ok := structOptionObject(v); ok {
			cleaned, _ := c.clean(m, depth+1)
			return cleaned, true
		}
		if rv.Kind() == reflect.Struct || !rv.IsNil() {
			if _, err := marshalRecovering(v); isCycleMarshalError(err) {
				c.recordCycle()
			}
		}
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			if em := rv.Type().Elem().Kind(); em == reflect.Pointer || em == reflect.Interface || em == reflect.Map || em == reflect.Slice || em == reflect.Struct {
				id, ok := c.enter(rv)
				if !ok {
					c.recordCycle()
					return v, true
				}
				defer c.leave(id)
				out := make(map[string]interface{}, rv.Len())
				for _, key := range rv.MapKeys() {
					if cleaned, keep := c.descend(key.String(), rv.MapIndex(key).Interface(), depth); keep {
						out[key.String()] = cleaned
					}
				}
				return out, true
			}
		}
	}
	return v, true
}

// marshalRecovering is json.Marshal that returns a panic of a value's own
// MarshalJSON / MarshalText as an error. The option walkers marshal typed
// option values only to read them; a marshaler that panics on a member the
// call never sends must not crash the call (v0.5.2 never marshaled it).
// A func or chan member of an option object is omitted, as JSON.stringify
// omits it, so one such member does not discard the other options.
func marshalRecovering(v interface{}) ([]byte, error) {
	return jsonstr.StdMarshalOmittingUnsupported(v)
}

// isCycleMarshalError reports the json.Marshal error of a value that
// contains itself.
func isCycleMarshalError(err error) bool {
	if errwalk.Is(err, cycleguard.ErrCycle) {
		return true
	}
	var unsupported *json.UnsupportedValueError
	return errwalk.AsTarget(err, &unsupported) && strings.Contains(unsupported.Str, "cycle")
}

// CheckOptionCycle returns an ArgumentError naming the option path and "reference
// cycle" when a provider option value (the value under providerOptions[provider],
// or a part of it) contains itself through a map, slice, pointer or typed struct;
// nil otherwise. A cyclic member must fail the call before a request is built:
// the option readers would otherwise skip it and send the request without it.
func CheckOptionCycle(provider string, raw interface{}) error {
	if raw == nil {
		return nil
	}
	// A value that holds one container through many paths is copied once per
	// path by the cleaner (2^k values): count it first and fail the call.
	if cycleguard.JSONExceeds(raw, cycleguard.WorkLimit) {
		return providererrors.NewArgumentError("providerOptions."+provider, "providerOptions."+provider+" is too large: its JSON form repeats shared values.", nil)
	}
	c := optionCleaner{active: map[optionPathKey]bool{}}
	c.clean(raw, 0)
	if !c.cycled {
		return nil
	}
	where := "providerOptions." + provider
	if c.cycle != "" {
		where += "." + c.cycle
	}
	return providererrors.NewArgumentError("providerOptions."+provider, where+" must not contain a reference cycle.", nil)
}

func describeOptionValue(v interface{}) string {
	if v == nil {
		return "null"
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Map, reflect.Struct:
		return "object"
	}
	return cycleguard.Sprintf("%T", v)
}

func typeIssue(path, expected string, v interface{}) error {
	return fmt.Errorf("invalid input: expected %s, received %s (at %s)", expected, describeOptionValue(v), path)
}

// OptString is z.string().
func OptString(path string, v interface{}) error {
	if v != nil && reflect.ValueOf(v).Kind() == reflect.String {
		return nil
	}
	return typeIssue(path, "string", v)
}

// OptBool is z.boolean().
func OptBool(path string, v interface{}) error {
	if v != nil && reflect.ValueOf(v).Kind() == reflect.Bool {
		return nil
	}
	return typeIssue(path, "boolean", v)
}

func isOptNumber(v interface{}) bool {
	if v == nil {
		return false
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return false
}

// OptNumber is z.number() (finite).
func OptNumber(path string, v interface{}) error {
	if isOptNumber(v) {
		return nil
	}
	return typeIssue(path, "number", v)
}

// OptBoolOrNumber is z.union([z.boolean(), z.number()]).
func OptBoolOrNumber(path string, v interface{}) error {
	if v != nil && reflect.ValueOf(v).Kind() == reflect.Bool || isOptNumber(v) {
		return nil
	}
	return typeIssue(path, "boolean | number", v)
}

// OptEnum is z.enum([...]).
func OptEnum(values ...string) OptionCheck {
	return func(path string, v interface{}) error {
		if v != nil && reflect.ValueOf(v).Kind() == reflect.String {
			s := reflect.ValueOf(v).String()
			for _, a := range values {
				if s == a {
					return nil
				}
			}
		}
		return fmt.Errorf("invalid option: expected one of %q (at %s)", values, path)
	}
}

// OptRecord is z.record(key, value): a plain object whose keys pass keyCheck
// (nil to accept any) and whose values pass valueCheck.
func OptRecord(keyCheck func(key string) error, valueCheck OptionCheck) OptionCheck {
	return func(path string, v interface{}) error {
		obj, ok := asOptionObject(v)
		if !ok {
			return typeIssue(path, "record", v)
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if keyCheck != nil {
				if err := keyCheck(k); err != nil {
					return fmt.Errorf("%s (at %s)", err.Error(), path)
				}
			}
			if valueCheck != nil {
				if err := valueCheck(path+"."+k, obj[k]); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// OptObject is z.object({...}) for a nested object.
func OptObject(schema OptionSchema) OptionCheck {
	return func(path string, v interface{}) error {
		obj, ok := asOptionObject(v)
		if !ok {
			return typeIssue(path, "object", v)
		}
		keys := make([]string, 0, len(schema))
		for k := range schema {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if member, present := obj[k]; present {
				if err := schema[k](path+"."+k, member); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// OptLiteral is z.literal("...").
func OptLiteral(want string) OptionCheck {
	return func(path string, v interface{}) error {
		if v != nil && reflect.ValueOf(v).Kind() == reflect.String && reflect.ValueOf(v).String() == want {
			return nil
		}
		return fmt.Errorf("invalid input: expected %q (at %s)", want, path)
	}
}

// OptStringMax is z.string().max(n) (length in UTF-16 code units like JS).
func OptStringMax(n int) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptString(path, v); err != nil {
			return err
		}
		if len(utf16.Encode([]rune(reflect.ValueOf(v).String()))) > n {
			return fmt.Errorf("too big: expected string to have <=%d characters (at %s)", n, path)
		}
		return nil
	}
}

// OptKeyMax is the key check for z.record(z.string().max(n), ...).
func OptKeyMax(n int) func(string) error {
	return func(key string) error {
		if len(utf16.Encode([]rune(key))) > n {
			return fmt.Errorf("too big: expected string key to have <=%d characters", n)
		}
		return nil
	}
}

// OptKeyNumeric is the key check for z.record(z.coerce.number<string>(), ...):
// the key must coerce (JS Number()) to a finite number (r91 core2-23: Go-only
// syntax such as "1_000", "-0x10" or hex floats is NaN in JS).
func OptKeyNumeric(key string) error {
	if f, ok := JSNumber(key); ok && !math.IsInf(f, 0) {
		return nil
	}
	return fmt.Errorf("invalid input: expected number key, received %q", key)
}

// OptNullable is schema.nullable().optional(): null is accepted.
func OptNullable(check OptionCheck) OptionCheck {
	return func(path string, v interface{}) error {
		if v == nil {
			return nil
		}
		return check(path, v)
	}
}

// OptInt is z.number().int() with optional bounds (nil = unbounded).
func OptInt(min, max *int) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptNumber(path, v); err != nil {
			return err
		}
		f := reflect.ValueOf(v)
		var n float64
		switch f.Kind() {
		case reflect.Float32, reflect.Float64:
			n = f.Float()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = float64(f.Int())
		default:
			n = float64(f.Uint())
		}
		// zod v4 .int() is a safe integer (|n| <= 2^53-1).
		if n != math.Trunc(n) || math.Abs(n) > maxSafeInteger {
			return typeIssue(path, "int", v)
		}
		if min != nil && n < float64(*min) {
			return fmt.Errorf("too small: expected number to be >=%d (at %s)", *min, path)
		}
		if max != nil && n > float64(*max) {
			return fmt.Errorf("too big: expected number to be <=%d (at %s)", *max, path)
		}
		return nil
	}
}

// OptPositive is z.number().positive() (> 0); integer additionally requires an
// integer value (z.number().int().positive()).
func OptPositive(integer bool) OptionCheck {
	return func(path string, v interface{}) error {
		if integer {
			one := 1
			return OptInt(&one, nil)(path, v)
		}
		if err := OptNumber(path, v); err != nil {
			return err
		}
		f := reflect.ValueOf(v)
		var n float64
		switch f.Kind() {
		case reflect.Float32, reflect.Float64:
			n = f.Float()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = float64(f.Int())
		default:
			n = float64(f.Uint())
		}
		if n <= 0 {
			return fmt.Errorf("too small: expected number to be >0 (at %s)", path)
		}
		return nil
	}
}

// OptStringLen is z.string().min(min).max(max) (UTF-16 length; max < 0 means no
// upper bound).
func OptStringLen(min, max int) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptString(path, v); err != nil {
			return err
		}
		n := len(utf16.Encode([]rune(reflect.ValueOf(v).String())))
		if n < min {
			return fmt.Errorf("too small: expected string to have >=%d characters (at %s)", min, path)
		}
		if max >= 0 && n > max {
			return fmt.Errorf("too big: expected string to have <=%d characters (at %s)", max, path)
		}
		return nil
	}
}

// OptAnd runs checks in order and returns the first failure.
func OptAnd(checks ...OptionCheck) OptionCheck {
	return func(path string, v interface{}) error {
		for _, c := range checks {
			if err := c(path, v); err != nil {
				return err
			}
		}
		return nil
	}
}

// OptMatch is .regex(re): the value must be a string matching re.
func OptMatch(re *regexp.Regexp, message string) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptString(path, v); err != nil {
			return err
		}
		if !re.MatchString(reflect.ValueOf(v).String()) {
			return fmt.Errorf("%s (at %s)", message, path)
		}
		return nil
	}
}

// OptNumberLiterals is z.union([z.literal(n), ...]) over numbers.
func OptNumberLiterals(values ...float64) OptionCheck {
	return func(path string, v interface{}) error {
		if isOptNumber(v) {
			rv := reflect.ValueOf(v)
			var n float64
			switch rv.Kind() {
			case reflect.Float32, reflect.Float64:
				n = rv.Float()
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				n = float64(rv.Int())
			default:
				n = float64(rv.Uint())
			}
			for _, want := range values {
				if n == want {
					return nil
				}
			}
		}
		return fmt.Errorf("invalid input: expected one of %v (at %s)", values, path)
	}
}

// OptTrue is z.literal(true).
func OptTrue(path string, v interface{}) error {
	if b, ok := v.(bool); ok && b {
		return nil
	}
	return fmt.Errorf("invalid input: expected true (at %s)", path)
}

// optFloat returns the numeric value of a number option (checked by OptNumber).
func optFloat(v interface{}) float64 {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int())
	}
	return float64(rv.Uint())
}

// OptRange is z.number().min(min).max(max) (use math.Inf for an open side).
func OptRange(min, max float64) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptNumber(path, v); err != nil {
			return err
		}
		f := optFloat(v)
		if f < min {
			return fmt.Errorf("too small: expected number to be >=%v (at %s)", min, path)
		}
		if f > max {
			return fmt.Errorf("too big: expected number to be <=%v (at %s)", max, path)
		}
		return nil
	}
}

// OptArray is z.array(item) with optional length bounds (max < 0: unbounded).
func OptArray(item OptionCheck, min, max int) OptionCheck {
	return func(path string, v interface{}) error {
		var items []interface{}
		switch list := v.(type) {
		case []interface{}:
			items = list
		default:
			rv := reflect.ValueOf(v)
			if v == nil || rv.Kind() != reflect.Slice {
				return typeIssue(path, "array", v)
			}
			items = make([]interface{}, rv.Len())
			for i := range items {
				items[i] = rv.Index(i).Interface()
			}
		}
		if len(items) < min {
			return fmt.Errorf("too small: expected array to have >=%d items (at %s)", min, path)
		}
		if max >= 0 && len(items) > max {
			return fmt.Errorf("too big: expected array to have <=%d items (at %s)", max, path)
		}
		if item != nil {
			for i, it := range items {
				// An array element cannot be absent: a typed nil element
				// ([]map[string]interface{}{nil}) is JSON null, as the
				// option cleaner and encoding/json read it.
				if isTypedNil(it) {
					it = nil
				}
				if err := item(fmt.Sprintf("%s[%d]", path, i), it); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// OptURL is z.url(): a string that parses as an absolute URL. httpsOnly adds
// z.url().startsWith("https://").
func OptURL(httpsOnly bool) OptionCheck {
	return func(path string, v interface{}) error {
		if err := OptString(path, v); err != nil {
			return err
		}
		s := reflect.ValueOf(v).String()
		// zod v4 z.url(): the JS-trimmed value must parse with the WHATWG URL
		// parser (new URL), so file:, http:/x and surrounding spaces are
		// valid (r91 core2-23). Its output (ZodURLValue) is what the
		// following startsWith check sees.
		if _, err := urlnorm.Parse(JSTrim(s)); err != nil {
			return fmt.Errorf("invalid string: expected a valid URL (at %s)", path)
		}
		if httpsOnly && !strings.HasPrefix(ZodURLValue(s), "https://") {
			return fmt.Errorf("invalid string: expected string to start with \"https://\" (at %s)", path)
		}
		return nil
	}
}

// ZodURLValue is the output of zod v4 z.url() for a valid URL: the value
// JS-trimmed, with every ASCII tab, LF and CR removed (zod
// stripTabAndNewline). The parsed options TS sends carry this value, so a
// provider reading a z.url() option sends ZodURLValue(v), not v.
func ZodURLValue(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, JSTrim(s))
}

// OptObjectWith is z.object({...}) for a nested object whose listed members
// are required (the others are optional, null rejected like .optional()).
func OptObjectWith(schema OptionSchema, required ...string) OptionCheck {
	inner := OptObject(schema)
	return func(path string, v interface{}) error {
		obj, ok := asOptionObject(v)
		if !ok {
			return typeIssue(path, "object", v)
		}
		for _, key := range required {
			if member, present := obj[key]; !present || member == nil {
				// Let the member's own check word the failure when present (null).
				if check, known := schema[key]; known {
					if err := check(path+"."+key, member); err != nil {
						return err
					}
				}
				return typeIssue(path+"."+key, "value", nil)
			}
		}
		return inner(path, v)
	}
}

// ValidateMapProviderOptions is ParseProviderOptions for providers whose
// option value may also be a typed Go struct (valid by construction): only the
// JSON-shaped (map) form is validated.
func ValidateMapProviderOptions(provider string, providerOptions map[string]interface{}, schema OptionSchema) error {
	raw := providerOptions[provider]
	if raw == nil || isTypedNil(raw) {
		return nil
	}
	if rv := reflect.ValueOf(raw); rv.Kind() != reflect.Map {
		return nil
	}
	if err := CheckOptionCycle(provider, raw); err != nil {
		return err
	}
	if cleaned, keep := cleanOptionValue(raw); keep {
		raw = cleaned
	}
	// Nested typed values (structs, typed slices) are valid by construction
	// and reach the wire through their JSON form, so validate that form.
	encoded, err := marshalRecovering(raw)
	if err != nil {
		// A cyclic or unencodable value never reaches the wire as a silent
		// cut: the call fails before a request is built.
		if isCycleMarshalError(err) {
			return providererrors.NewArgumentError("providerOptions."+provider, "providerOptions."+provider+" must not contain a reference cycle.", err)
		}
		return providererrors.NewArgumentError("providerOptions."+provider, "providerOptions."+provider+" cannot be encoded as JSON: "+err.Error(), err)
	}
	var normalized interface{}
	if json.Unmarshal(encoded, &normalized) != nil {
		return nil
	}
	_, err = ParseProviderOptions(provider, map[string]interface{}{provider: normalized}, schema)
	return err
}

// NormalizeOptionsJSONChecked is NormalizeOptionsJSON for a caller that can
// fail the call: a value that is too large (it repeats shared values past the
// work budget) or cannot be encoded as JSON is an *errors.ArgumentError
// instead of being returned unchanged. The standing rule is that provider
// options the SDK cannot read are an error with zero requests, never a call
// that goes out without them. A func or chan member is omitted, not an error.
func NormalizeOptionsJSONChecked(options map[string]interface{}) (map[string]interface{}, error) {
	if options == nil {
		return nil, nil
	}
	if cycleguard.JSONExceeds(options, cycleguard.WorkLimit) {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions is too large: its JSON form repeats shared values.", nil)
	}
	cleaned, _ := cleanOptionValue(options)
	encoded, err := marshalRecovering(cleaned)
	if err != nil {
		if isCycleMarshalError(err) {
			// name the provider key, as CheckOptionCycle does
			keys := make([]string, 0, len(options))
			for k := range options {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if cerr := CheckOptionCycle(k, options[k]); cerr != nil {
					return nil, cerr
				}
			}
		}
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions cannot be encoded as JSON: "+err.Error(), err)
	}
	var normalized map[string]interface{}
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions cannot be decoded as a JSON object: "+err.Error(), err)
	}
	return normalized, nil
}

// NormalizeOptionsJSON returns options read through their JSON form, so
// nested Go-typed values ([]string, []map[string]string, ints, typed structs)
// have the same shape (`[]interface{}`, `map[string]interface{}`, float64) the
// map-based option readers expect. It is the form ValidateMapProviderOptions
// validates. The input is returned unchanged when it cannot be encoded or is
// too large: call NormalizeOptionsJSONChecked where the caller can fail.
func NormalizeOptionsJSON(options map[string]interface{}) map[string]interface{} {
	if options == nil {
		return nil
	}
	// Typed nil pointers, maps and slices (and nil fields of typed option
	// structs) are absent options, not null: drop them before encoding.
	if cycleguard.JSONExceeds(options, cycleguard.WorkLimit) {
		return options // too large to copy: left as it is, like a value that cannot be encoded
	}
	cleaned, _ := cleanOptionValue(options)
	encoded, err := marshalRecovering(cleaned)
	if err != nil {
		return options
	}
	var normalized map[string]interface{}
	if json.Unmarshal(encoded, &normalized) != nil {
		return options
	}
	return normalized
}
