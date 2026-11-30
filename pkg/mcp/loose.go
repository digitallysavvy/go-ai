package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// The TS MCP schemas are z.looseObject / .loose() (passthrough): keys the
// schema does not name survive parsing. Go structs only have the named
// fields, so each loose type carries the rest in an Extra map that the
// decoder fills and the encoder writes back.

// jsonFieldNames returns the wire names of the struct type's exported
// fields (from their json tags).
func jsonFieldNames(t reflect.Type) map[string]bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	names := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		names[name] = true
	}
	return names
}

// decodeLooseExtra returns the keys of the JSON object data that the struct
// type of known does not declare.
func decodeLooseExtra(data []byte, known interface{}) map[string]interface{} {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	names := jsonFieldNames(reflect.TypeOf(known))
	var extra map[string]interface{}
	for k, v := range raw {
		if names[k] {
			continue
		}
		var val interface{}
		// zod copies a passthrough value as parsed: the entry decoder has
		// applied the prototype check where TS secure-parses, and a
		// response.json() body keeps a nested __proto__ key.
		if err := jsonexact.UnmarshalPlain(v, &val); err != nil {
			continue
		}
		if extra == nil {
			extra = map[string]interface{}{}
		}
		extra[k] = val
	}
	return extra
}

// marshalLoose encodes base (a struct value) and appends the members the
// declared fields did not write: the Extra keys that base does not declare
// (sorted), and the members the decoded wire object carried with a value an
// omitempty field drops (see presentEmpty).
func marshalLoose(base interface{}, extra map[string]interface{}) ([]byte, error) {
	return marshalLooseWith(base, extra, false)
}

// marshalLooseWith is marshalLoose; with keepNamed it also writes an Extra
// member named like a declared field when the declared field wrote nothing (a
// member decodeTolerant moved out of its typed field).
func marshalLooseWith(base interface{}, extra map[string]interface{}, keepNamed bool) ([]byte, error) {
	// A value a caller put in a schema, metadata or Extra may carry its own
	// MarshalJSON that panics: the encoding is an error that says so.
	return cycleguard.CatchMarshal(fmt.Sprintf("mcp: encoding %T", base), func() ([]byte, error) {
		return marshalLooseUnguarded(base, extra, keepNamed)
	})
}

func marshalLooseUnguarded(base interface{}, extra map[string]interface{}, keepNamed bool) ([]byte, error) {
	// The Extra field is `json:"-"`, but a non-finite number in it would
	// still make jsonstr.Marshal's null rewrite miscount the numbers it
	// replaced: encode the declared fields without it.
	out, err := jsonstr.Marshal(withoutExtra(base))
	if err != nil {
		return out, err
	}
	rv := reflect.ValueOf(base)
	present := wirePresentTokens(rv)
	if len(extra) == 0 && len(present) == 0 {
		return out, nil
	}
	names := jsonFieldNames(rv.Type())
	var written map[string]json.RawMessage
	if keepNamed || len(present) > 0 {
		if json.Unmarshal(out, &written) != nil {
			written = nil
		}
	}
	more := map[string][]byte{}
	for k, v := range extra {
		if names[k] {
			if _, ok := written[k]; !keepNamed || written == nil || ok {
				continue
			}
		}
		vb, err := jsonstr.Marshal(v)
		if err != nil {
			return nil, err
		}
		more[k] = vb
	}
	for _, tok := range present {
		if _, ok := written[tok.name]; ok || written == nil {
			continue
		}
		if _, ok := more[tok.name]; ok {
			continue
		}
		vb := []byte("null")
		if !tok.null {
			f := rv.FieldByIndex(tok.index)
			if vb, err = jsonstr.Marshal(f.Interface()); err != nil {
				return nil, err
			}
		}
		more[tok.name] = vb
	}
	if len(more) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(more))
	for k := range more {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	body := bytes.TrimSuffix(out, []byte("}"))
	buf.Write(body)
	needComma := len(bytes.TrimSpace(body)) > 1
	for _, k := range keys {
		kb, _ := jsonstr.Marshal(k) //nolint:errcheck // strings always encode
		if needComma {
			buf.WriteByte(',')
		}
		needComma = true
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(more[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// withoutExtra returns base with its Extra map (a struct field tagged
// `json:"-"`) cleared, or base itself when it has none.
func withoutExtra(base interface{}) interface{} {
	rv := reflect.ValueOf(base)
	if rv.Kind() != reflect.Struct {
		return base
	}
	f, ok := rv.Type().FieldByName("Extra")
	if !ok || f.Type.Kind() != reflect.Map || f.Tag.Get("json") != "-" {
		return base
	}
	cp := reflect.New(rv.Type()).Elem()
	cp.Set(rv)
	cp.FieldByIndex(f.Index).Set(reflect.Zero(f.Type))
	return cp.Interface()
}

// wirePresentField is the hidden string field of a loose type that records,
// as written by presentEmpty, the members its wire object carried with a value
// the omitempty field drops.
const wirePresentField = "wirePresent"

type wirePresentToken struct {
	name  string
	null  bool
	index []int
}

// presentEmpty returns what a loose type records in its wirePresent field:
// the wire names of the omitempty fields of the struct type of decoded whose
// member the JSON object data carried with a value that omitempty drops (an
// empty string, array or object, false, 0), or with null. TS keeps those
// members (`title: ""`, `_meta: {}`, `required: false`, `description: null`);
// without this, encoding the decoded value would drop them. A null member of a
// field that cannot hold null is recorded as "name=null". The names are
// sorted and joined with ",".
func presentEmpty(data []byte, decoded interface{}) string {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return ""
	}
	return presentEmptyRaw(raw, decoded)
}

func presentEmptyRaw(raw map[string]json.RawMessage, decoded interface{}) string {
	v := reflect.ValueOf(decoded)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || len(raw) == 0 {
		return ""
	}
	t := v.Type()
	var tokens []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || !strings.Contains(","+opts+",", ",omitempty,") {
			continue
		}
		rawVal, ok := raw[name]
		if !ok {
			continue
		}
		fv := v.Field(i)
		isNull := bytes.Equal(bytes.TrimSpace(rawVal), []byte("null"))
		switch {
		case isNull && !canBeNil(fv.Kind()):
			tokens = append(tokens, name+"=null")
		case isEmptyJSONValue(fv):
			tokens = append(tokens, name)
		}
	}
	sort.Strings(tokens)
	return strings.Join(tokens, ",")
}

func canBeNil(k reflect.Kind) bool {
	switch k {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice:
		return true
	}
	return false
}

// isEmptyJSONValue is encoding/json's isEmptyValue: what omitempty drops.
func isEmptyJSONValue(v reflect.Value) bool {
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
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

// wirePresentTokens reads the wirePresent field of the struct value rv, with
// the field index of each recorded name.
func wirePresentTokens(rv reflect.Value) []wirePresentToken {
	if rv.Kind() != reflect.Struct {
		return nil
	}
	pf, ok := rv.Type().FieldByName(wirePresentField)
	if !ok || pf.Type.Kind() != reflect.String {
		return nil
	}
	recorded := rv.FieldByIndex(pf.Index).String()
	if recorded == "" {
		return nil
	}
	byName := map[string][]int{}
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			byName[name] = f.Index
		}
	}
	var out []wirePresentToken
	for _, tok := range strings.Split(recorded, ",") {
		name, isNull := strings.CutSuffix(tok, "=null")
		if idx, ok := byName[name]; ok {
			out = append(out, wirePresentToken{name: name, null: isNull, index: idx})
		}
	}
	return out
}

// looseExtraRaw is the JSON object of the members decodeLooseExtra returns,
// written from the server's own JSON text: the undeclared members are kept
// as sent, so a value that does not survive a Go re-encode (a number beyond
// the double range, which JSON.parse reads as Infinity) is still there for
// Extra().
func looseExtraRaw(data []byte, known interface{}) string {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return ""
	}
	return looseExtraRawMap(raw, known)
}

// looseExtraRawMap is looseExtraRaw for an object already split into members.
func looseExtraRawMap(raw map[string]json.RawMessage, known interface{}) string {
	names := jsonFieldNames(reflect.TypeOf(known))
	keys := make([]string, 0, len(raw))
	for k := range raw {
		if !names[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := jsonstr.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		if json.Compact(&buf, raw[k]) != nil {
			return ""
		}
	}
	buf.WriteByte('}')
	return buf.String()
}

func decodeLooseExtraJSON(s string) map[string]interface{} {
	if s == "" {
		return nil
	}
	// Member by member, as decodeLooseExtra: one value that does not decode
	// does not hide the others.
	return decodeLooseExtra([]byte(s), struct{}{})
}

// marshalKeepingInfinity is jsonstr.Marshal for a decoded generic value (maps,
// slices and scalars from an interface{} decode) that writes +-Inf, which a
// number beyond the double range decodes to (JSON.parse reads Infinity), as the
// literal 1e999 / -1e999 instead of null, so that decoding the text again (as
// Extra() does) gives the Infinity back.
func marshalKeepingInfinity(v interface{}) ([]byte, error) {
	return jsonstr.Marshal(infinityAsNumber(v))
}

func infinityAsNumber(v interface{}) interface{} {
	switch x := v.(type) {
	case float64:
		switch {
		case math.IsInf(x, 1):
			return json.Number("1e999")
		case math.IsInf(x, -1):
			return json.Number("-1e999")
		}
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = infinityAsNumber(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = infinityAsNumber(e)
		}
		return out
	}
	return v
}
