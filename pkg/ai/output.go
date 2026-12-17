package ai

import (
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Output represents a specification for how to handle model output
// It defines both the expected response format and how to parse the output
type Output[OUTPUT any, PARTIAL any] interface {
	// ResponseFormat returns the response format to use for the model
	ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error)

	// ParseCompleteOutput parses the complete output from the model
	ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) (OUTPUT, error)

	// ParsePartialOutput parses partial output from streaming responses
	ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[PARTIAL], error)
}

// ParseCompleteOutputOptions contains options for parsing complete output
type ParseCompleteOutputOptions struct {
	Text         string
	Response     *types.ResponseMetadata
	Usage        *types.Usage
	FinishReason types.FinishReason
}

// ParsePartialOutputOptions contains options for parsing partial output
type ParsePartialOutputOptions struct {
	Text string
}

// PartialOutput represents a partial output result
type PartialOutput[T any] struct {
	Partial T
}

// outputProcessor is an internal non-generic interface used by GenerateText and StreamText
// to process outputs without needing to know the concrete type parameter T.
// All concrete Output[T, P] implementations satisfy this interface.
type outputProcessor interface {
	ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error)
	parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error)
	// parsePartialOutput returns (value, hasValue, err). hasValue is false
	// only when there isn't enough content to parse anything yet
	// (TS: `result` itself is undefined); a JSON null is a legitimate parsed
	// value (hasValue=true, value=nil) and must not be conflated with "not
	// parseable yet" (audit row 84f5d1b / WG4).
	parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (value interface{}, hasValue bool, err error)
}

// =============================================================================
// SchemaFor Helper
// =============================================================================

// SchemaFor creates a Schema for the Go type T by reflecting on it the way
// encoding/json reads it, so a value that json.Marshal writes validates
// against the schema and a schema-valid document decodes into T. It is the one
// schema rule of the package: ObjectOutput[T], ArrayOutput[T] and NewTool all
// use it.
//
// Struct fields: json tags name the fields ("-" skips one); embedded structs
// and embedded struct pointers are promoted, and a shadowed field is dropped,
// exactly as encoding/json does it; unexported fields are skipped.
//
// Required and nullable: a field is optional (zod .optional()) when encoding/json
// may leave its key out: it has omitempty or omitzero, or it is promoted
// through an embedded pointer. Every other field is required, a pointer field
// too: json.Marshal always writes its key, null when the pointer is nil, which
// is zod .nullable() (nullable and required). validate:"required" or
// jsonschema:"required" makes a field required regardless. A pointer (at any
// depth, also an element or map value) is nullable, written as TS writes
// .nullable(): a plain string, number or boolean as {"type": [T, "null"]},
// anything else (integer, a string with rules, enum, const, time, object,
// array, map, $ref) as {"anyOf": [T, {"type": "null"}]}. Only the schema the
// model is sent requires a nullable pointer field: the reply is validated as
// before, so a reply without the key is still accepted and decodes to nil.
//
// Every object schema generated from a struct is sent closed
// (additionalProperties: false) as TS zodSchema does, so the model is told not
// to send unknown keys; a map is not closed (its additionalProperties is the
// value schema). Validation follows zod, whose
// object parse strips unknown keys instead of failing: the schema that
// validates a reply is the same schema without the closing, so a model reply
// with an extra key is accepted and the extra key is ignored when the value is
// decoded into T.
//
// Field tags: description:"..." (or jsonschema:"description=..." or
// jsonschema_description:"...") becomes the description, and the go-playground
// rules validate:"oneof=a b" (enum), min, max, len, gt, gte, lt and lte
// (minLength/maxLength, minimum/maximum, minItems/maxItems) are stated in the
// schema; other validate rules are ignored. A named string type is described
// as a string, so its enum comes from the oneof tag.
//
// Kinds: string, boolean, integer (an 8, 16 or 32 bit kind has its range, an
// unsigned kind a minimum of 0), number, slice and array (always with items; an
// array also has maxItems), []byte as a string (base64), a map with string,
// integer or text-marshaler keys as an object with additionalProperties,
// time.Time as a "date-time" string, time.Duration as an integer (nanoseconds,
// as encoding/json writes it), a type with MarshalText or UnmarshalText as a
// string, json.RawMessage, interface{} and a type with MarshalJSON or
// UnmarshalJSON as any value (a schema without a type, the only such node).
// A field encoding/json cannot carry (chan, func, complex) is left out. A
// struct that contains itself is described with a $ref to a definition under
// "definitions" ("#/definitions/__schemaN"), never "#", so the schema stays
// valid when ArrayOutput hoists it under items.
//
// The schema the model is sent has "$schema":
// "http://json-schema.org/draft-07/schema#" at its root (only there), as TS
// zodSchema writes it; ArrayOutput and the array mode of GenerateObject and
// StreamObject strip it from the element and write it at the wrapper root.
//
// Example:
//
//	type Recipe struct {
//	    Name        string   `json:"name"`
//	    Ingredients []string `json:"ingredients"`
//	}
//
//	output := ObjectOutput[Recipe](ObjectOutputOptions{
//	    Schema: SchemaFor[Recipe](),
//	})
func SchemaFor[T any]() schema.Schema {
	return sfSchemaOf(reflect.TypeFor[T](), false)
}

// sfSchemaOf builds SchemaFor's schema for t. object states that the value is
// a JSON object (a tool input): a root that is any JSON value (a struct with
// its own UnmarshalJSON) is then described as {"type":"object"}, as a tool's
// input schema must be.
func sfSchemaOf(t reflect.Type, object bool) *sfSchema {
	wire, check := reflectJSONSchema(t, false), reflectJSONSchema(t, true)
	if object && len(wire) == 0 {
		wire, check = map[string]interface{}{"type": "object"}, map[string]interface{}{"type": "object"}
	}
	// The schema the model is sent carries the draft-07 marker at its root, as
	// TS zodSchema writes it; positions that embed it below a root (an array
	// output's items) strip it, as TS Output.array does.
	wire["$schema"] = sfDraft07
	return &sfSchema{typ: t, validator: &sfValidator{wire: wire, check: schema.NewJSONSchema(check)}}
}

// sfDraft07 is the JSON Schema dialect marker TS zodSchema writes at the root.
const sfDraft07 = "http://json-schema.org/draft-07/schema#"

// sfSchema is SchemaFor's schema: the closed JSON Schema is what the model is
// sent, the open one (no additionalProperties: false) is what validates a
// reply, as TS zodSchema sends the closed schema and validates with zod, which
// strips unknown keys.
type sfSchema struct {
	typ       reflect.Type
	validator *sfValidator
}

// Validator returns the validator; nil for a nil or zero sfSchema.
func (s *sfSchema) Validator() schema.Validator {
	if s == nil || s.validator == nil {
		return nil
	}
	return s.validator
}

// MarshalJSON writes the closed JSON Schema the model is sent, so a SchemaFor
// schema used where a JSON Schema is expected (a tool's Parameters put in a
// request body) serializes as the schema, as the *schema.SimpleJSONSchema it
// replaced did; {} for a nil or zero sfSchema.
func (s *sfSchema) MarshalJSON() ([]byte, error) {
	if s == nil || s.validator == nil {
		return []byte("{}"), nil
	}
	return s.validator.MarshalJSON()
}

// sfStripUnknown returns v without the keys the schema of a SchemaFor type does
// not declare, as zod's object parse returns it. A reply is decoded into T by
// encoding/json, which matches a key to a field ignoring case: an undeclared
// key ("NAME") would otherwise overwrite the declared one. A schema from
// anywhere else (and a nil one) leaves v as it is.
func sfStripUnknown(s schema.Schema, v interface{}) interface{} {
	if ss, ok := s.(*sfSchema); ok && ss != nil && ss.typ != nil {
		return sfStrip(v, ss.typ)
	}
	return v
}

// sfStrip copies v, a decoded JSON value, without the object keys the Go type
// t has no JSON field of that exact name for. It follows the value, not the
// type, so a recursive type ends where the value does.
func sfStrip(v interface{}, t reflect.Type) interface{} {
	t = sfDeref(t)
	if t == nil || t.Kind() == reflect.Pointer || t == sfTimeType || t == sfJSONNumberType || sfAnyJSON(t) || sfText(t) {
		return v
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]interface{})
		if !ok {
			return v
		}
		fields := map[string]reflect.Type{}
		for _, f := range sfFields(t) {
			fields[f.name] = f.typ
		}
		out := make(map[string]interface{}, len(obj))
		for k, x := range obj {
			if ft, known := fields[k]; known {
				out[k] = sfStrip(x, ft)
			}
		}
		return out
	case reflect.Slice, reflect.Array:
		arr, ok := v.([]interface{})
		if !ok {
			return v
		}
		out := make([]interface{}, len(arr))
		for i, x := range arr {
			out[i] = sfStrip(x, t.Elem())
		}
		return out
	case reflect.Map:
		obj, ok := v.(map[string]interface{})
		if !ok {
			return v
		}
		out := make(map[string]interface{}, len(obj))
		for k, x := range obj {
			out[k] = sfStrip(x, t.Elem())
		}
		return out
	}
	return v
}

type sfValidator struct {
	wire  map[string]interface{}
	check *schema.JSONSchemaValidator
}

// Validate checks data against the schema without the closing.
func (v *sfValidator) Validate(data interface{}) error { return v.check.Validate(data) }

// JSONSchema returns the closed schema the model is sent.
func (v *sfValidator) JSONSchema() map[string]interface{} { return v.wire }

// MarshalJSON writes the closed schema the model is sent; {} for a nil
// validator.
func (v *sfValidator) MarshalJSON() ([]byte, error) {
	if v == nil || v.wire == nil {
		return []byte("{}"), nil
	}
	return jsonstr.StdMarshal(v.wire)
}

var (
	sfTimeType       = reflect.TypeFor[time.Time]()
	sfJSONNumberType = reflect.TypeFor[json.Number]()
	sfRawMessageType = reflect.TypeFor[json.RawMessage]()
	sfJSONMarshaler  = reflect.TypeFor[json.Marshaler]()
	sfJSONUnmarshal  = reflect.TypeFor[json.Unmarshaler]()
	sfTextMarshaler  = reflect.TypeFor[encoding.TextMarshaler]()
	sfTextUnmarshal  = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// sfImplements reports whether t or *t implements iface.
func sfImplements(t, iface reflect.Type) bool {
	return t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
}

// maxSFDerefs bounds the pointer levels sfDeref removes.
const maxSFDerefs = 64

// sfDeref removes every pointer level from t. A pointer type that points to
// itself (type P *P) is returned still a pointer after a bounded number of
// levels; callers treat that as a type JSON cannot carry.
func sfDeref(t reflect.Type) reflect.Type {
	for i := 0; t != nil && t.Kind() == reflect.Pointer; i++ {
		if i >= maxSFDerefs {
			return t
		}
		t = t.Elem()
	}
	return t
}

// sfAnyJSON reports a type whose JSON form is its own: json.RawMessage or a
// type with MarshalJSON / UnmarshalJSON (time.Time is handled before).
func sfAnyJSON(t reflect.Type) bool {
	return t == sfRawMessageType || sfImplements(t, sfJSONMarshaler) || sfImplements(t, sfJSONUnmarshal)
}

// sfText reports a type encoded as a JSON string by MarshalText / UnmarshalText.
func sfText(t reflect.Type) bool {
	return sfImplements(t, sfTextMarshaler) || sfImplements(t, sfTextUnmarshal)
}

// reflectJSONSchema generates a JSON Schema map from a reflect.Type.
// open leaves out the additionalProperties: false of struct objects.
func reflectJSONSchema(t reflect.Type, open bool) map[string]interface{} {
	t = sfDeref(t)
	if t != nil && t.Kind() == reflect.Interface {
		// Any JSON value: the schema without a type, as TS zod3 z.any() at
		// the root (a tool input root is made an object by sfSchemaOf).
		return map[string]interface{}{}
	}
	if t == nil || t.Kind() == reflect.Pointer {
		return map[string]interface{}{"type": "object"}
	}
	b := &sfBuilder{defNames: map[reflect.Type]string{}, open: open}
	b.recursive = sfFindRecursive(t)
	out := b.typeSchema(t, sfTags{}, true)
	if out == nil {
		return map[string]interface{}{"type": "object"}
	}
	if b.defs != nil {
		out["definitions"] = b.defs
	}
	return out
}

type sfBuilder struct {
	open      bool
	recursive map[reflect.Type]bool
	defNames  map[reflect.Type]string
	defs      map[string]interface{}
}

// sfField is one JSON field of a struct as encoding/json sees it.
type sfField struct {
	name        string
	tagged      bool
	index       []int
	typ         reflect.Type
	quoted      bool
	omit        bool // omitempty or omitzero
	viaPtr      bool // promoted through an embedded pointer
	description string
	tags        sfTags
	forceReq    bool // jsonschema:"required"
}

// required reports whether the field is in the object's required list. wire
// is the schema the model is sent: there a pointer field without omitempty or
// omitzero is required (json.Marshal always writes its key, null when nil; zod
// .nullable() is required). The schema that validates a reply (wire false)
// keeps such a pointer optional, so a reply without the key is accepted and
// decodes to nil as before.
func (f sfField) required(wire bool) bool {
	if f.tags.required || f.forceReq {
		return true
	}
	if f.omit || f.viaPtr {
		return false
	}
	return wire || f.typ.Kind() != reflect.Pointer
}

// sfFields is encoding/json's typeFields: the exported fields of t, embedded
// structs promoted by the Go visibility rules, shadowed names resolved, in
// field order.
func sfFields(t reflect.Type) []sfField {
	type item struct {
		typ    reflect.Type
		index  []int
		viaPtr bool
	}
	var current []item
	next := []item{{typ: t}}
	var count, nextCount map[reflect.Type]int
	visited := map[reflect.Type]bool{}
	var fields []sfField
	for len(next) > 0 {
		current, next = next, current[:0]
		count, nextCount = nextCount, map[reflect.Type]int{}
		for _, f := range current {
			if visited[f.typ] {
				continue
			}
			visited[f.typ] = true
			for i := range f.typ.NumField() {
				sf := f.typ.Field(i)
				if sf.Anonymous {
					ft := sf.Type
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if !sf.IsExported() && ft.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name := jsontag.Name(tag)
				index := make([]int, len(f.index)+1)
				copy(index, f.index)
				index[len(f.index)] = i
				ft := sf.Type
				isPtr := ft.Kind() == reflect.Pointer
				if ft.Name() == "" && isPtr {
					ft = ft.Elem()
				}
				if name != "" || !sf.Anonymous || ft.Kind() != reflect.Struct {
					field := sfField{
						name:        name,
						tagged:      name != "",
						index:       index,
						typ:         sf.Type,
						quoted:      jsontag.HasOption(tag, "string"),
						omit:        jsontag.HasOption(tag, "omitempty") || jsontag.HasOption(tag, "omitzero"),
						viaPtr:      f.viaPtr,
						description: sfDescription(sf.Tag),
						tags:        sfParseValidate(sf.Tag.Get("validate")),
					}
					for _, part := range sfSplitCommas(sf.Tag.Get("jsonschema")) {
						if part == "required" {
							field.forceReq = true
						}
					}
					if field.name == "" {
						field.name = sf.Name
					}
					fields = append(fields, field)
					if count[f.typ] > 1 {
						// Two embeddings of the same type at one depth
						// annihilate each other (encoding/json).
						fields = append(fields, fields[len(fields)-1])
					}
					continue
				}
				nextCount[ft]++
				if nextCount[ft] == 1 {
					next = append(next, item{typ: ft, index: index, viaPtr: f.viaPtr || isPtr})
				}
			}
		}
	}
	sort.SliceStable(fields, func(i, j int) bool {
		x := fields
		if x[i].name != x[j].name {
			return x[i].name < x[j].name
		}
		if len(x[i].index) != len(x[j].index) {
			return len(x[i].index) < len(x[j].index)
		}
		if x[i].tagged != x[j].tagged {
			return x[i].tagged
		}
		return sfIndexLess(x[i].index, x[j].index)
	})
	out := fields[:0]
	for advance, i := 0, 0; i < len(fields); i += advance {
		fi := fields[i]
		advance = 1
		for advance < len(fields)-i && fields[i+advance].name == fi.name {
			advance++
		}
		if advance == 1 {
			out = append(out, fi)
			continue
		}
		g := fields[i : i+advance]
		if len(g[0].index) == len(g[1].index) && g[0].tagged == g[1].tagged {
			continue // ambiguous: encoding/json drops them all
		}
		out = append(out, g[0])
	}
	fields = out
	sort.Slice(fields, func(i, j int) bool { return sfIndexLess(fields[i].index, fields[j].index) })
	return fields
}

func sfIndexLess(a, b []int) bool {
	for k, x := range a {
		if k >= len(b) {
			return false
		}
		if x != b[k] {
			return x < b[k]
		}
	}
	return len(a) < len(b)
}

// sfDescription reads jsonschema:"description=...", jsonschema_description or
// description, the tags the schema package reads.
func sfDescription(tag reflect.StructTag) string {
	for _, part := range sfSplitCommas(tag.Get("jsonschema")) {
		if v, ok := strings.CutPrefix(part, "description="); ok {
			return v
		}
	}
	if d := tag.Get("jsonschema_description"); d != "" {
		return d
	}
	return tag.Get("description")
}

// sfSplitCommas splits a jsonschema tag on commas not escaped as \,.
func sfSplitCommas(s string) []string {
	if s == "" {
		return nil
	}
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == ',':
			cur.WriteByte(',')
			i++
		case s[i] == ',':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(s[i])
		}
	}
	return append(parts, cur.String())
}

// sfTags are the go-playground validate rules a schema can state.
type sfTags struct {
	required bool
	min, max *float64
	exMin    *float64
	exMax    *float64
	length   *float64
	oneof    []string
	// eq is the operand of validate:"eq=...", written as a const (zod z.literal).
	eq *string
}

var sfOneofRE = regexp.MustCompile(`'[^']*'|\S+`)

func sfParseValidate(tag string) sfTags {
	var t sfTags
	for _, rule := range strings.Split(tag, ",") {
		if rule == "dive" || strings.HasPrefix(rule, "keys") {
			break // the rest applies to elements
		}
		if strings.Contains(rule, "|") {
			continue
		}
		name, param, _ := strings.Cut(rule, "=")
		switch name {
		case "required":
			t.required = true
			continue
		case "eq":
			v := param
			t.eq = &v
			continue
		case "oneof":
			for _, v := range sfOneofRE.FindAllString(param, -1) {
				t.oneof = append(t.oneof, strings.Trim(v, "'"))
			}
			continue
		}
		n, err := strconv.ParseFloat(param, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			continue
		}
		switch name {
		case "min", "gte":
			if t.min == nil || n > *t.min {
				t.min = &n
			}
		case "max", "lte":
			if t.max == nil || n < *t.max {
				t.max = &n
			}
		case "gt":
			t.exMin = &n
		case "lt":
			t.exMax = &n
		case "len":
			t.length = &n
		}
	}
	return t
}

func sfNumber(f float64) interface{} {
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

// bounds resolves min/max/len/gt/lt to inclusive integer size bounds.
func (t sfTags) sizeBounds() (lo, hi *int64) {
	// TS zod3 length: minLength = max(minLength, n), maxLength =
	// min(maxLength, n); go-playground also requires every rule, so a len
	// outside min/max leaves an unsatisfiable schema in both.
	l, h := t.min, t.max
	if t.length != nil {
		if l == nil || *t.length > *l {
			l = t.length
		}
		if h == nil || *t.length < *h {
			h = t.length
		}
	}
	if t.exMin != nil {
		v := math.Floor(*t.exMin) + 1
		if l == nil || v > *l {
			l = &v
		}
	}
	if t.exMax != nil {
		v := math.Ceil(*t.exMax) - 1
		if h == nil || v < *h {
			h = &v
		}
	}
	if l != nil && *l > 0 {
		v := sfClampInt(math.Ceil(*l))
		lo = &v
	}
	if h != nil && *h >= 0 {
		v := sfClampInt(math.Floor(*h))
		hi = &v
	}
	return lo, hi
}

// sfClampInt converts a whole-valued rule parameter to int64 within the
// double-exact range (a conversion beyond int64 is implementation-defined).
func sfClampInt(f float64) int64 {
	const limit = 1 << 53
	return int64(math.Max(-limit, math.Min(limit, f)))
}

func (t sfTags) applySize(s map[string]interface{}, minKey, maxKey string) {
	lo, hi := t.sizeBounds()
	if lo != nil {
		s[minKey] = *lo
	}
	if hi != nil {
		s[maxKey] = *hi
	}
}

// applyConst writes validate:"eq=..." as a const, as TS zod z.literal is
// written, when the operand reads as a value of the field's kind.
func (t sfTags) applyConst(s map[string]interface{}, kind reflect.Kind) {
	if t.eq == nil {
		return
	}
	switch kind {
	case reflect.String:
		s["const"] = *t.eq
	case reflect.Bool:
		if b, err := strconv.ParseBool(*t.eq); err == nil {
			s["const"] = b
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		if n, err := strconv.ParseFloat(*t.eq, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			s["const"] = sfNumber(n)
		}
	}
}

func (t sfTags) applyEnum(s map[string]interface{}, number bool) {
	if len(t.oneof) == 0 {
		return
	}
	enum := make([]interface{}, 0, len(t.oneof))
	for _, v := range t.oneof {
		if !number {
			enum = append(enum, v)
			continue
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return
		}
		enum = append(enum, sfNumber(n))
	}
	s["enum"] = enum
}

func (t sfTags) applyNumber(s map[string]interface{}, kind reflect.Kind) {
	lo, hi := t.min, t.max
	var kLo, kHi float64
	hasKind := true
	switch kind {
	case reflect.Int8:
		kLo, kHi = math.MinInt8, math.MaxInt8
	case reflect.Int16:
		kLo, kHi = math.MinInt16, math.MaxInt16
	case reflect.Int32:
		kLo, kHi = math.MinInt32, math.MaxInt32
	case reflect.Uint8:
		kLo, kHi = 0, math.MaxUint8
	case reflect.Uint16:
		kLo, kHi = 0, math.MaxUint16
	case reflect.Uint32:
		kLo, kHi = 0, math.MaxUint32
	case reflect.Uint, reflect.Uint64, reflect.Uintptr:
		kLo = 0
		hasKind = false
		if lo == nil || *lo < 0 {
			z := 0.0
			lo = &z
		}
	default:
		hasKind = false
	}
	if hasKind {
		if lo == nil || kLo > *lo {
			lo = &kLo
		}
		if hi == nil || kHi < *hi {
			hi = &kHi
		}
	}
	if t.exMin != nil && (lo == nil || *t.exMin >= *lo) {
		s["exclusiveMinimum"] = sfNumber(*t.exMin)
	} else if lo != nil {
		s["minimum"] = sfNumber(*lo)
	}
	if t.exMax != nil && (hi == nil || *t.exMax <= *hi) {
		s["exclusiveMaximum"] = sfNumber(*t.exMax)
	} else if hi != nil {
		s["maximum"] = sfNumber(*hi)
	}
	t.applyEnum(s, true)
}

// sfFindRecursive returns the types that occur inside themselves: structs and
// named slice, array and map types (type Tree []Tree, type Doc map[string]Doc).
// Only a named type can contain itself, so a cycle always passes one.
func sfFindRecursive(root reflect.Type) map[reflect.Type]bool {
	rec := map[reflect.Type]bool{}
	onStack := map[reflect.Type]bool{}
	done := map[reflect.Type]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		t = sfDeref(t)
		if t == nil {
			return
		}
		switch t.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map, reflect.Struct:
		default:
			return
		}
		if t == sfTimeType || t == sfJSONNumberType || sfAnyJSON(t) || sfText(t) {
			return
		}
		if t.Name() != "" {
			if onStack[t] {
				rec[t] = true
				return
			}
			if done[t] {
				return
			}
			onStack[t] = true
			defer func() {
				onStack[t] = false
				done[t] = true
			}()
		}
		if t.Kind() == reflect.Struct {
			for _, f := range sfFields(t) {
				walk(f.typ)
			}
			return
		}
		walk(t.Elem())
	}
	walk(root)
	return rec
}

// objectSchema is a struct's object schema.
func (b *sfBuilder) objectSchema(t reflect.Type) map[string]interface{} {
	properties := map[string]interface{}{}
	required := []string{}
	for _, f := range sfFields(t) {
		ps := b.fieldSchema(f)
		if ps == nil {
			continue
		}
		properties[f.name] = ps
		if f.required(!b.open) {
			required = append(required, f.name)
		}
	}
	out := map[string]interface{}{"type": "object", "properties": properties}
	if len(required) > 0 {
		out["required"] = required
	}
	// TS addAdditionalPropertiesToJsonSchema closes every object schema it
	// sends; zod's parse (the open schema) strips unknown keys.
	if !b.open {
		out["additionalProperties"] = false
	}
	return out
}

// fieldSchema is a property's schema, or nil for a field JSON cannot carry.
func (b *sfBuilder) fieldSchema(f sfField) map[string]interface{} {
	var s map[string]interface{}
	switch {
	case f.quoted && sfQuotable(sfDeref(f.typ).Kind()):
		// json ",string": the value is a JSON string.
		s = map[string]interface{}{"type": "string"}
		if f.typ.Kind() == reflect.Pointer {
			s = sfNullable(s)
		}
	default:
		s = b.typeSchema(f.typ, f.tags, false)
		if s == nil {
			return nil
		}
	}
	if f.description == "" {
		return s
	}
	if _, isRef := s["$ref"]; isRef {
		return map[string]interface{}{"description": f.description, "allOf": []interface{}{s}}
	}
	s["description"] = f.description
	return s
}

func sfQuotable(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// sfNullable makes s accept null, as TS parseNullableDef (zod3-to-json-schema
// parsers/nullable.ts) and the zod/v4 conversion write .nullable(): a plain
// string, number or boolean (a schema that is only {"type": T}, no rule,
// enum, const or format: zod's primitive without checks) becomes
// {"type": [T, "null"]}; anything else (an integer, which is zod's
// number().int(), a string with rules, a time, an object, an array, a map, a
// $ref, any value) becomes {"anyOf": [s, {"type": "null"}]}.
func sfNullable(s map[string]interface{}) map[string]interface{} {
	if len(s) == 1 {
		switch t := s["type"]; t {
		case "string", "number", "boolean":
			return map[string]interface{}{"type": []interface{}{t, "null"}}
		}
	}
	return map[string]interface{}{"anyOf": []interface{}{s, map[string]interface{}{"type": "null"}}}
}

// typeSchema is the schema of a Go type with the field's rules applied; nil
// when encoding/json cannot carry the type. A pointer (at any depth) makes
// the schema nullable unless root.
func (b *sfBuilder) typeSchema(t reflect.Type, tags sfTags, root bool) map[string]interface{} {
	if t.Kind() == reflect.Pointer {
		target := sfDeref(t)
		if target.Kind() == reflect.Pointer {
			return nil // a pointer type that points to itself
		}
		inner := b.typeSchema(target, tags, root)
		if inner == nil || root {
			return inner
		}
		return sfNullable(inner)
	}
	s := map[string]interface{}{}
	switch {
	case t == sfTimeType:
		s["type"] = "string"
		s["format"] = "date-time"
		return s
	case t == sfJSONNumberType:
		// encoding/json writes a json.Number as a JSON number.
		s["type"] = "number"
		tags.applyNumber(s, reflect.Float64)
		return s
	case sfAnyJSON(t):
		return s // any JSON value
	case sfText(t):
		// A text-marshaled enum type (type Level int with MarshalText) is
		// still a string the validate rules describe.
		s["type"] = "string"
		lo, hi := tags.sizeBounds()
		if lo != nil {
			s["minLength"] = *lo
		}
		if hi != nil {
			s["maxLength"] = *hi
		}
		tags.applyEnum(s, false)
		return s
	}
	if b.recursive[t] && !root {
		return map[string]interface{}{"$ref": "#/definitions/" + b.defName(t)}
	}
	switch t.Kind() {
	case reflect.Bool:
		s["type"] = "boolean"
		tags.applyConst(s, reflect.Bool)
	case reflect.String:
		s["type"] = "string"
		lo, hi := tags.sizeBounds()
		if lo != nil {
			s["minLength"] = *lo
		}
		if hi != nil {
			s["maxLength"] = *hi
		}
		tags.applyEnum(s, false)
		tags.applyConst(s, reflect.String)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		s["type"] = "integer"
		tags.applyNumber(s, t.Kind())
		tags.applyConst(s, t.Kind())
	case reflect.Float32, reflect.Float64:
		s["type"] = "number"
		tags.applyNumber(s, t.Kind())
		tags.applyConst(s, t.Kind())
	case reflect.Slice, reflect.Array:
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 && !sfAnyJSON(t.Elem()) && !sfText(t.Elem()) {
			// encoding/json: a []byte is a base64 string.
			s["type"] = "string"
			return s
		}
		items := b.typeSchema(t.Elem(), sfTags{}, false)
		if items == nil {
			return nil
		}
		s["type"] = "array"
		s["items"] = items
		tags.applySize(s, "minItems", "maxItems")
		if t.Kind() == reflect.Array {
			if hi, ok := s["maxItems"].(int64); !ok || hi > int64(t.Len()) {
				s["maxItems"] = int64(t.Len())
			}
		}
	case reflect.Map:
		s["type"] = "object"
		keyPattern, keyOK := sfMapKey(t.Key())
		if !keyOK {
			return nil // encoding/json cannot write or read this map
		}
		// zod z.record writes propertyNames next to additionalProperties.
		names := map[string]interface{}{"type": "string"}
		if keyPattern != "" {
			names["pattern"] = keyPattern
		}
		s["propertyNames"] = names
		if e := t.Elem(); e.Kind() == reflect.Interface && sfDeref(e) == e {
			s["additionalProperties"] = true
		} else {
			values := b.typeSchema(e, sfTags{}, false)
			if values == nil {
				return nil
			}
			s["additionalProperties"] = values
		}
		tags.applySize(s, "minProperties", "maxProperties")
	case reflect.Struct:
		return b.objectSchema(t)
	case reflect.Interface:
		return s // any JSON value
	default:
		return nil
	}
	return s
}

// defName returns the definitions name of a recursive type, generating its
// definition on first use.
func (b *sfBuilder) defName(t reflect.Type) string {
	if name, ok := b.defNames[t]; ok {
		return name
	}
	name := "__schema" + strconv.Itoa(len(b.defNames))
	b.defNames[t] = name
	if b.defs == nil {
		b.defs = map[string]interface{}{}
	}
	b.defs[name] = map[string]interface{}{} // reserve the name
	if body := b.typeSchema(t, sfTags{}, true); body != nil {
		b.defs[name] = body
	}
	return name
}

// sfMapKey reports whether encoding/json can write a map key of type k, and
// the pattern an integer key text matches.
func sfMapKey(k reflect.Type) (pattern string, ok bool) {
	if k.Kind() == reflect.String {
		return "", true
	}
	if sfImplements(k, sfTextMarshaler) {
		return "", true
	}
	switch k.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "^-?[0-9]+$", true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return "^[0-9]+$", true
	}
	return "", false
}

// NoObjectGeneratedError is returned when object generation fails
type NoObjectGeneratedError struct {
	Message      string
	Cause        error
	Text         string
	Response     *types.ResponseMetadata
	Usage        *types.Usage
	FinishReason types.FinishReason
}

// Error returns the message alone, as TS NoObjectGeneratedError.message does;
// the underlying parse or validation error is Cause (errors.Unwrap).
func (e *NoObjectGeneratedError) Error() string {
	return e.Message
}

// ErrorName is the TS error name, used where TS shows error.name or
// error.toString().
func (e *NoObjectGeneratedError) ErrorName() string { return "AI_NoObjectGeneratedError" }

func (e *NoObjectGeneratedError) Unwrap() error {
	return e.Cause
}

// outputValueAs converts a parsed (and validated) JSON value to T through its
// JSON text. TS returns the parsed value itself, so a number beyond the
// double range stays Infinity (JSON.parse of 1e400). encoding/json cannot
// write it: the value is then returned as is when T holds it (interface{},
// map[string]interface{}, []interface{}), and otherwise converted from its
// JSON.stringify text, where a non-finite number is null (ruling 4).
func outputValueAs[T any](v interface{}) (T, error) {
	var typed T
	data, err := jsonstr.StdMarshalRecovering(v)
	if err != nil {
		var unsupported *json.UnsupportedValueError
		if !errwalk.AsTarget(err, &unsupported) {
			return typed, err
		}
		if same, ok := v.(T); ok {
			return same, nil
		}
		if data, err = jsonstr.Marshal(v); err != nil {
			return typed, err
		}
	}
	if err := json.Unmarshal(data, &typed); err != nil {
		return typed, err
	}
	return typed, nil
}

// =============================================================================
// Text Output
// =============================================================================

// textOutput is the implementation of Output for plain text generation
type textOutput struct{}

// TextOutput creates an output specification for generating plain text
// This is the default output mode.
func TextOutput() Output[string, string] {
	return &textOutput{}
}

func (o *textOutput) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	return &provider.ResponseFormat{
		Type: "text",
	}, nil
}

func (o *textOutput) ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) (string, error) {
	return options.Text, nil
}

func (o *textOutput) ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[string], error) {
	return &PartialOutput[string]{
		Partial: options.Text,
	}, nil
}

func (o *textOutput) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	return o.ParseCompleteOutput(ctx, opts)
}

func (o *textOutput) parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (interface{}, bool, error) {
	r, err := o.ParsePartialOutput(ctx, opts)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, nil
	}
	return r.Partial, true, nil
}

// =============================================================================
// Object Output
// =============================================================================

// ObjectOutputOptions contains options for object output generation
type ObjectOutputOptions struct {
	// Schema defines the structure of the object to generate
	Schema schema.Schema

	// Name is an optional name of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema name)
	Name string

	// Description is an optional description of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema description)
	Description string
}

// objectOutput is the implementation of Output for typed object generation
type objectOutput[T any] struct {
	schema      schema.Schema
	name        string
	description string
}

// ObjectOutput creates an output specification for generating typed objects using schemas
// When the model generates a text response, it will return an object that matches the schema.
//
// Example:
//
//	type Person struct {
//	    Name string `json:"name"`
//	    Age  int    `json:"age"`
//	}
//
//	output := ObjectOutput[Person](ObjectOutputOptions{
//	    Schema: schema.NewSimpleJSONSchema(map[string]interface{}{
//	        "type": "object",
//	        "properties": map[string]interface{}{
//	            "name": map[string]interface{}{"type": "string"},
//	            "age":  map[string]interface{}{"type": "integer"},
//	        },
//	        "required": []string{"name", "age"},
//	    }),
//	    Name:        "person",
//	    Description: "Information about a person",
//	})
func ObjectOutput[T any](opts ObjectOutputOptions) Output[T, T] {
	return &objectOutput[T]{
		schema:      schemaOrNil(opts.Schema),
		name:        opts.Name,
		description: opts.Description,
	}
}

func (o *objectOutput[T]) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	if o.schema == nil {
		return nil, requiredSchemaError("Schema is required for object output.")
	}
	var jsonSchema interface{} = o.schema.Validator().JSONSchema()
	if ordered, ok := o.schema.(*schema.OrderedSchema); ok && ordered != nil {
		// Its source key order, as generateObject sends it
		// (objectResponseSchema) and TS keeps the JSON schema's keys.
		jsonSchema = ordered
	} else if ordered, ok := schema.OrderedParameters(o.schema); ok {
		// A struct schema: its fields in declaration order, as the TS zod
		// object keeps its keys.
		jsonSchema = ordered
	}

	format := &provider.ResponseFormat{
		Type:   "json",
		Schema: jsonSchema,
	}

	if o.name != "" {
		format.Name = o.name
	}
	if o.description != "" {
		format.Description = o.description
	}

	return format, nil
}

func (o *objectOutput[T]) ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) (T, error) {
	var zero T
	if o.schema == nil {
		return zero, requiredSchemaError("Schema is required for object output.")
	}

	// Parse JSON
	var result interface{}
	if err := securejson.Unmarshal([]byte(options.Text), &result); err != nil {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: could not parse the response.",
			Cause:        singleJSONParseError(options.Text, err),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	result = schema.ApplyDefaults(result, o.schema)

	// Validate against schema (TS safeValidateTypes: the cause is a
	// TypeValidationError holding the value).
	if err := o.schema.Validator().Validate(result); err != nil {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(result, err.Error(), err),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	typedResult, err := outputValueAs[T](sfStripUnknown(o.schema, result))
	if err != nil {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        err,
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	return typedResult, nil
}

func (o *objectOutput[T]) ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[T], error) {
	if o.schema == nil {
		return nil, nil
	}
	// Try to parse as partial JSON
	parseResult := jsonparser.ParsePartialJSON(options.Text)
	if parseResult.State == jsonparser.ParseStateFailed || parseResult.State == jsonparser.ParseStateUndefinedInput {
		return nil, nil
	}

	// Convert to expected type
	// Note: This does not validate partial results, matching TypeScript behavior
	partial, err := outputValueAs[T](sfStripUnknown(o.schema, parseResult.Value))
	if err != nil {
		return nil, nil
	}

	return &PartialOutput[T]{
		Partial: partial,
	}, nil
}

func (o *objectOutput[T]) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	return o.ParseCompleteOutput(ctx, opts)
}

func (o *objectOutput[T]) parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (interface{}, bool, error) {
	r, err := o.ParsePartialOutput(ctx, opts)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, nil
	}
	return r.Partial, true, nil
}

// =============================================================================
// Array Output
// =============================================================================

// ArrayOutputOptions contains options for array output generation
type ArrayOutputOptions[ELEMENT any] struct {
	// ElementSchema defines the structure of each array element
	ElementSchema schema.Schema

	// Name is an optional name of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema name)
	Name string

	// Description is an optional description of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema description)
	Description string

	// MinItems is an optional minimum number of elements to generate. Placed
	// on the "elements" JSON Schema property and validated against the final
	// parsed array. Mirrors TS Output.array()'s minItems (audit row d4485fe
	// / WG4).
	MinItems *int

	// MaxItems is an optional maximum number of elements to generate. Placed
	// on the "elements" JSON Schema property and validated against the final
	// parsed array, and against streamed partial output once exceeded.
	// Mirrors TS Output.array()'s maxItems (audit row d4485fe / WG4).
	MaxItems *int
}

// arrayOutput is the implementation of Output for array generation
type arrayOutput[ELEMENT any] struct {
	elementSchema schema.Schema
	name          string
	description   string
	minItems      *int
	maxItems      *int
	// constructErr holds a synchronous constructor-time validation failure
	// (invalid minItems/maxItems), surfaced lazily from ResponseFormat/
	// ParseCompleteOutput/ParsePartialOutput since ArrayOutput itself has no
	// error return, matching this file's other Output constructors.
	constructErr error
}

// ArrayOutput creates an output specification for generating arrays of elements
// When the model generates a text response, it will return an array of elements.
//
// Element Streaming:
// ArrayOutput supports element streaming, which allows you to receive individual
// array elements as they are generated during streaming. Use the ElementStream or
// ElementStreamWithOutput functions to access this functionality.
//
// Example (Standard):
//
//	output := ArrayOutput[Person](ArrayOutputOptions[Person]{
//	    ElementSchema: schema.NewSimpleJSONSchema(personSchema),
//	    Name:          "people",
//	    Description:   "List of people",
//	})
//
// Example (With Element Streaming):
//
//	result, _ := StreamText(ctx, StreamTextOptions{...})
//	elements := ElementStreamWithOutput(result, output)
//	for elem := range elements {
//	    fmt.Printf("Element %d: %v\n", elem.Index, elem.Element)
//	}
func ArrayOutput[ELEMENT any](opts ArrayOutputOptions[ELEMENT]) Output[[]ELEMENT, []ELEMENT] {
	o := &arrayOutput[ELEMENT]{
		elementSchema: schemaOrNil(opts.ElementSchema),
		name:          opts.Name,
		description:   opts.Description,
		minItems:      opts.MinItems,
		maxItems:      opts.MaxItems,
	}
	if err := validateArrayBound("minItems", opts.MinItems); err != nil {
		o.constructErr = err
		return o
	}
	if err := validateArrayBound("maxItems", opts.MaxItems); err != nil {
		o.constructErr = err
		return o
	}
	if opts.MinItems != nil && opts.MaxItems != nil && *opts.MinItems > *opts.MaxItems {
		o.constructErr = &providererrors.InvalidArgumentError{
			Field:   "minItems",
			Value:   *opts.MinItems,
			Message: "minItems must be less than or equal to maxItems",
		}
	}
	return o
}

// validateArrayBound mirrors TS output.ts's validateArrayBound: non-negative
// (Go's *int is already integer-typed, so only the sign check applies).
func validateArrayBound(name string, value *int) error {
	if value == nil {
		return nil
	}
	if *value < 0 {
		return &providererrors.InvalidArgumentError{
			Field:   name,
			Value:   *value,
			Message: fmt.Sprintf("%s must be greater than or equal to 0", name),
		}
	}
	return nil
}

// arrayLengthValidationError mirrors TS output.ts's
// getArrayLengthValidationError.
func arrayLengthValidationError(length int, minItems, maxItems *int) error {
	if minItems != nil && length < *minItems {
		return fmt.Errorf("elements array must contain at least %d items", *minItems)
	}
	if maxItems != nil && length > *maxItems {
		return fmt.Errorf("elements array must contain at most %d items", *maxItems)
	}
	return nil
}

func (o *arrayOutput[ELEMENT]) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	if o.constructErr != nil {
		return nil, o.constructErr
	}
	if o.elementSchema == nil {
		return nil, requiredSchemaError("Element schema is required for array output.")
	}

	elementJSONSchema := cloneSchemaMap(o.elementSchema.Validator().JSONSchema())

	// Remove $schema from element schema if present
	delete(elementJSONSchema, "$schema")

	// Hoist definitions/$defs from the element schema to the wrapper root:
	// putting them under "items" instead would break "#/$defs/..." /
	// "#/definitions/..." refs, which resolve against the document root, not
	// "items" (audit row 72ec74f / WG4).
	definitions, hasDefinitions := elementJSONSchema["definitions"]
	if hasDefinitions {
		delete(elementJSONSchema, "definitions")
	}
	defs, hasDefs := elementJSONSchema["$defs"]
	if hasDefs {
		delete(elementJSONSchema, "$defs")
	}

	elementsSchema := map[string]interface{}{
		"type":  "array",
		"items": elementJSONSchema,
	}
	if o.minItems != nil {
		elementsSchema["minItems"] = *o.minItems
	}
	if o.maxItems != nil {
		elementsSchema["maxItems"] = *o.maxItems
	}

	// Create array wrapper schema
	arraySchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#",
	}
	if hasDefinitions {
		arraySchema["definitions"] = definitions
	}
	if hasDefs {
		arraySchema["$defs"] = defs
	}
	arraySchema["type"] = "object"
	arraySchema["properties"] = map[string]interface{}{
		"elements": elementsSchema,
	}
	arraySchema["required"] = []string{"elements"}
	arraySchema["additionalProperties"] = false

	format := &provider.ResponseFormat{
		Type:   "json",
		Schema: arraySchema,
	}
	if ordered, ok := orderedArrayResponseSchema(o.elementSchema, o.minItems, o.maxItems); ok {
		// A struct or ordered element schema: its keys in source order,
		// as the TS object spread keeps them.
		format.Schema = ordered
	}

	if o.name != "" {
		format.Name = o.name
	}
	if o.description != "" {
		format.Description = o.description
	}

	return format, nil
}

func (o *arrayOutput[ELEMENT]) ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) ([]ELEMENT, error) {
	if o.elementSchema == nil {
		return nil, requiredSchemaError("Element schema is required for array output.")
	}
	var outerValue interface{}
	if err := securejson.Unmarshal([]byte(options.Text), &outerValue); err != nil {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: could not parse the response.",
			Cause:        singleJSONParseError(options.Text, err),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	wrapper, ok := outerValue.(map[string]interface{})
	if !ok {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object with an elements array", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	rawElements, ok := wrapper["elements"]
	if !ok {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object with an elements array", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}
	elementsArray, ok := rawElements.([]interface{})
	if !ok {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object with an elements array", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	if lengthErr := arrayLengthValidationError(len(elementsArray), o.minItems, o.maxItems); lengthErr != nil {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(elementsArray, lengthErr.Error(), lengthErr),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	// Validate and convert each element
	elements := make([]ELEMENT, len(elementsArray))
	for i, elem := range elementsArray {
		elem = schema.ApplyDefaults(elem, o.elementSchema)
		// Validate element against schema
		if err := o.elementSchema.Validator().Validate(elem); err != nil {
			return nil, &NoObjectGeneratedError{
				Message:      "No object generated: response did not match schema.",
				Cause:        objectTypeValidationError(elem, err.Error(), err),
				Text:         options.Text,
				Response:     options.Response,
				Usage:        options.Usage,
				FinishReason: options.FinishReason,
			}
		}

		// Convert to typed element
		typedElem, err := outputValueAs[ELEMENT](sfStripUnknown(o.elementSchema, elem))
		if err != nil {
			return nil, &NoObjectGeneratedError{
				Message:      "No object generated: could not convert element",
				Cause:        err,
				Text:         options.Text,
				Response:     options.Response,
				Usage:        options.Usage,
				FinishReason: options.FinishReason,
			}
		}

		elements[i] = typedElem
	}

	return elements, nil
}

func (o *arrayOutput[ELEMENT]) ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[[]ELEMENT], error) {
	if o.elementSchema == nil {
		return nil, nil
	}
	// Try to parse as partial JSON
	parseResult := jsonparser.ParsePartialJSON(options.Text)
	if parseResult.State == jsonparser.ParseStateFailed || parseResult.State == jsonparser.ParseStateUndefinedInput {
		return nil, nil
	}

	// Check if it has an elements array
	parsedMap, ok := parseResult.Value.(map[string]interface{})
	if !ok {
		return nil, nil
	}

	elementsRaw, ok := parsedMap["elements"]
	if !ok {
		return nil, nil
	}

	elementsArray, ok := elementsRaw.([]interface{})
	if !ok {
		return nil, nil
	}

	// Parse each complete element. In partial mode the final element may still
	// be streaming, so match TS by ignoring only that last incomplete element.
	isRepaired := parseResult.State == jsonparser.ParseStateRepaired
	elements := make([]ELEMENT, 0, len(elementsArray))
	for i, elemRaw := range elementsArray {
		if i == len(elementsArray)-1 && isRepaired {
			break
		}

		elemRaw = schema.ApplyDefaults(elemRaw, o.elementSchema)

		// Validate element
		if err := o.elementSchema.Validator().Validate(elemRaw); err != nil {
			continue
		}

		// Convert to typed element
		typedElem, err := outputValueAs[ELEMENT](sfStripUnknown(o.elementSchema, elemRaw))
		if err != nil {
			continue
		}

		elements = append(elements, typedElem)
	}

	return &PartialOutput[[]ELEMENT]{
		Partial: elements,
	}, nil
}

func (o *arrayOutput[ELEMENT]) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	return o.ParseCompleteOutput(ctx, opts)
}

func (o *arrayOutput[ELEMENT]) parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (interface{}, bool, error) {
	r, err := o.ParsePartialOutput(ctx, opts)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, nil
	}
	return r.Partial, true, nil
}

// =============================================================================
// Choice Output
// =============================================================================

// ChoiceOutputOptions contains options for choice output generation
type ChoiceOutputOptions[CHOICE ~string] struct {
	// Options is the list of available choices
	Options []CHOICE

	// Name is an optional name of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema name)
	Name string

	// Description is an optional description of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema description)
	Description string
}

// choiceOutput is the implementation of Output for choice generation
type choiceOutput[CHOICE ~string] struct {
	options     []CHOICE
	name        string
	description string
}

// ChoiceOutput creates an output specification for generating a choice from a list of options
// When the model generates a text response, it will return one of the choice options.
//
// Example:
//
//	type Sentiment string
//	const (
//	    Positive Sentiment = "positive"
//	    Negative Sentiment = "negative"
//	    Neutral  Sentiment = "neutral"
//	)
//
//	output := ChoiceOutput[Sentiment](ChoiceOutputOptions[Sentiment]{
//	    Options:     []Sentiment{Positive, Negative, Neutral},
//	    Name:        "sentiment",
//	    Description: "The sentiment of the text",
//	})
func ChoiceOutput[CHOICE ~string](opts ChoiceOutputOptions[CHOICE]) Output[CHOICE, CHOICE] {
	return &choiceOutput[CHOICE]{
		options:     opts.Options,
		name:        opts.Name,
		description: opts.Description,
	}
}

func (o *choiceOutput[CHOICE]) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	// Convert options to []string for schema
	enumValues := make([]string, len(o.options))
	for i, opt := range o.options {
		enumValues[i] = string(opt)
	}

	choiceSchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type":    "object",
		"properties": map[string]interface{}{
			"result": map[string]interface{}{
				"type": "string",
				"enum": enumValues,
			},
		},
		"required":             []string{"result"},
		"additionalProperties": false,
	}

	format := &provider.ResponseFormat{
		Type:   "json",
		Schema: choiceSchema,
	}

	if o.name != "" {
		format.Name = o.name
	}
	if o.description != "" {
		format.Description = o.description
	}

	return format, nil
}

func (o *choiceOutput[CHOICE]) ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) (CHOICE, error) {
	var zero CHOICE

	var outerValue interface{}
	if err := securejson.Unmarshal([]byte(options.Text), &outerValue); err != nil {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: could not parse the response.",
			Cause:        singleJSONParseError(options.Text, err),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	wrapper, ok := outerValue.(map[string]interface{})
	if !ok {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object that contains a choice value.", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}
	rawResult, ok := wrapper["result"]
	if !ok {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object that contains a choice value.", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}
	result, ok := rawResult.(string)
	if !ok {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object that contains a choice value.", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	// Validate that result is one of the options
	var found bool
	for _, opt := range o.options {
		if result == string(opt) {
			found = true
			break
		}
	}

	if !found {
		return zero, &NoObjectGeneratedError{
			Message:      "No object generated: response did not match schema.",
			Cause:        objectTypeValidationError(outerValue, "response must be an object that contains a choice value.", nil),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	return CHOICE(result), nil
}

func (o *choiceOutput[CHOICE]) ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[CHOICE], error) {
	// Try to parse as partial JSON
	parseResult := jsonparser.ParsePartialJSON(options.Text)
	if parseResult.State == jsonparser.ParseStateFailed || parseResult.State == jsonparser.ParseStateUndefinedInput {
		return nil, nil
	}

	// Check if it has a result field
	parsedMap, ok := parseResult.Value.(map[string]interface{})
	if !ok {
		return nil, nil
	}

	resultRaw, ok := parsedMap["result"]
	if !ok {
		return nil, nil
	}

	resultStr, ok := resultRaw.(string)
	if !ok {
		return nil, nil
	}

	// Find potential matches (for partial strings)
	var potentialMatches []CHOICE
	for _, opt := range o.options {
		optStr := string(opt)
		if len(resultStr) <= len(optStr) && optStr[:len(resultStr)] == resultStr {
			potentialMatches = append(potentialMatches, opt)
		}
	}

	if parseResult.State == jsonparser.ParseStateSuccessful {
		for _, opt := range potentialMatches {
			if resultStr == string(opt) {
				return &PartialOutput[CHOICE]{
					Partial: opt,
				}, nil
			}
		}
		return nil, nil
	}

	if len(potentialMatches) == 1 {
		return &PartialOutput[CHOICE]{
			Partial: potentialMatches[0],
		}, nil
	}

	return nil, nil
}

func (o *choiceOutput[CHOICE]) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	return o.ParseCompleteOutput(ctx, opts)
}

func (o *choiceOutput[CHOICE]) parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (interface{}, bool, error) {
	r, err := o.ParsePartialOutput(ctx, opts)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, nil
	}
	return r.Partial, true, nil
}

// =============================================================================
// JSON Output (Untyped)
// =============================================================================

// JSONOutputOptions contains options for JSON output generation
type JSONOutputOptions struct {
	// Name is an optional name of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema name)
	Name string

	// Description is an optional description of the output
	// Used by some providers for additional LLM guidance (e.g., via tool or schema description)
	Description string
}

// jsonOutput is the implementation of Output for unstructured JSON generation
type jsonOutput struct {
	name        string
	description string
}

// JSONOutput creates an output specification for generating unstructured JSON
// When the model generates a text response, it will return a JSON value (object, array, etc.)
//
// Example:
//
//	output := JSONOutput(JSONOutputOptions{
//	    Name:        "data",
//	    Description: "Arbitrary JSON data",
//	})
func JSONOutput(opts JSONOutputOptions) Output[interface{}, interface{}] {
	return &jsonOutput{
		name:        opts.Name,
		description: opts.Description,
	}
}

func (o *jsonOutput) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	format := &provider.ResponseFormat{
		Type: "json",
	}

	if o.name != "" {
		format.Name = o.name
	}
	if o.description != "" {
		format.Description = o.description
	}

	return format, nil
}

func (o *jsonOutput) ParseCompleteOutput(ctx context.Context, options ParseCompleteOutputOptions) (interface{}, error) {
	// Parse JSON
	var result interface{}
	if err := securejson.Unmarshal([]byte(options.Text), &result); err != nil {
		return nil, &NoObjectGeneratedError{
			Message:      "No object generated: could not parse the response.",
			Cause:        singleJSONParseError(options.Text, err),
			Text:         options.Text,
			Response:     options.Response,
			Usage:        options.Usage,
			FinishReason: options.FinishReason,
		}
	}

	return result, nil
}

func (o *jsonOutput) ParsePartialOutput(ctx context.Context, options ParsePartialOutputOptions) (*PartialOutput[interface{}], error) {
	// Try to parse as partial JSON
	parseResult := jsonparser.ParsePartialJSON(options.Text)
	if parseResult.State == jsonparser.ParseStateFailed || parseResult.State == jsonparser.ParseStateUndefinedInput {
		return nil, nil
	}

	return &PartialOutput[interface{}]{
		Partial: parseResult.Value,
	}, nil
}

func (o *jsonOutput) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	return o.ParseCompleteOutput(ctx, opts)
}

func (o *jsonOutput) parsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (interface{}, bool, error) {
	r, err := o.ParsePartialOutput(ctx, opts)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, nil
	}
	return r.Partial, true, nil
}
