package ai

// Reference implementations: the walkers of this package as they were at
// 4f4eb4625, before the round-105 cycle guards, renamed with the
// r106coreOld_ prefix. r106core_diff_test.go compares the guarded functions
// with them on random acyclic values.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strconv"

	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
)

func r106coreOld_canonicalJSON(value interface{}) ([]byte, error) {
	var buf bytes.Buffer
	if err := r106coreOld_writeCanonicalJSON(&buf, value); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func r106coreOld_writeCanonicalJSON(buf *bytes.Buffer, value interface{}) error {
	switch v := value.(type) {
	case nil:
		buf.WriteString("null")
		return nil
	case string:
		writeJSString(buf, v)
		return nil
	case bool:
		if v {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return nil
	case float64:
		writeJSNumber(buf, v)
		return nil
	case float32:
		writeJSNumber(buf, float64(v))
		return nil
	case int:
		writeJSNumber(buf, float64(v))
		return nil
	case int8:
		writeJSNumber(buf, float64(v))
		return nil
	case int16:
		writeJSNumber(buf, float64(v))
		return nil
	case int32:
		writeJSNumber(buf, float64(v))
		return nil
	case int64:
		writeJSNumber(buf, float64(v))
		return nil
	case uint:
		writeJSNumber(buf, float64(v))
		return nil
	case uint8:
		writeJSNumber(buf, float64(v))
		return nil
	case uint16:
		writeJSNumber(buf, float64(v))
		return nil
	case uint32:
		writeJSNumber(buf, float64(v))
		return nil
	case uint64:
		writeJSNumber(buf, float64(v))
		return nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return err
		}
		writeJSNumber(buf, f)
		return nil
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		// JS Array.prototype.sort compares UTF-16 code units; Go compares
		// bytes. They agree except for supplementary-plane vs U+E000..U+FFFF
		// ordering, so sort by UTF-16 to stay byte-identical.
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		buf.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSString(buf, key)
			buf.WriteByte(':')
			if err := r106coreOld_writeCanonicalJSON(buf, v[key]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	case []interface{}:
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := r106coreOld_writeCanonicalJSON(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	case json.RawMessage:
		var decoded interface{}
		if err := json.Unmarshal(v, &decoded); err != nil {
			return err
		}
		return r106coreOld_writeCanonicalJSON(buf, decoded)
	default:
		rv := reflect.ValueOf(value)
		if (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface || rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice) && rv.IsNil() {
			buf.WriteString("null")
			return nil
		}
		// Structs, typed maps and slices: normalize through encoding/json to
		// the generic JSON value model, then canonicalize.
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var decoded interface{}
		if err := json.Unmarshal(data, &decoded); err != nil {
			return err
		}
		return r106coreOld_writeCanonicalJSON(buf, decoded)
	}
}

func r106coreOld_hashFingerprintCanonical(value interface{}) (string, error) {
	var buf bytes.Buffer
	if err := r106coreOld_writeFingerprintCanonical(&buf, value); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func r106coreOld_writeFingerprintCanonical(buf *bytes.Buffer, value interface{}) error {
	switch v := value.(type) {
	case jsUndefined:
		buf.WriteString("undefined")
	case nil:
		buf.WriteString("null")
	case string:
		writeJSString(buf, v)
	case bool:
		buf.WriteString(strconv.FormatBool(v))
	case json.Number:
		// Normalize like JS (JSON.stringify(1.0) === "1", not "1.0"), rather
		// than writing the decoded literal verbatim.
		f, err := v.Float64()
		if err != nil {
			return err
		}
		writeJSNumber(buf, f)
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSString(buf, k)
			buf.WriteByte(':')
			if err := r106coreOld_writeFingerprintCanonical(buf, v[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []interface{}:
		buf.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if _, undef := e.(jsUndefined); undef {
				buf.WriteString("null")
				continue
			}
			if err := r106coreOld_writeFingerprintCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		// Structs, typed maps and slices: normalize through encoding/json.
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var generic interface{}
		if err := dec.Decode(&generic); err != nil {
			return err
		}
		return r106coreOld_writeFingerprintCanonical(buf, generic)
	}
	return nil
}

func r106coreOld_cloneSchemaMap(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for key, value := range in {
		out[key] = r106coreOld_cloneSchemaValue(value)
	}
	return out
}

func r106coreOld_cloneSchemaValue(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		return r106coreOld_cloneSchemaMap(v)
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = r106coreOld_cloneSchemaValue(item)
		}
		return out
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	default:
		return v
	}
}

func r106coreOld_cloneApprovalJSON(value interface{}) interface{} {
	switch v := value.(type) {
	case nil:
		return nil
	case map[string]interface{}:
		if v == nil {
			return v
		}
		out := make(map[string]interface{}, len(v))
		for key, item := range v {
			out[key] = r106coreOld_cloneApprovalJSON(item)
		}
		return out
	case []interface{}:
		if v == nil {
			return v
		}
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = r106coreOld_cloneApprovalJSON(item)
		}
		return out
	case string, bool, float64, float32, int, int64, int32, uint, uint64, uint32, json.Number:
		return v
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Map:
		if rv.IsNil() {
			return value
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), r106coreOld_cloneApprovalElem(iter.Value(), rv.Type().Elem()))
		}
		return out.Interface()
	case reflect.Slice:
		if rv.IsNil() {
			return value
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(r106coreOld_cloneApprovalElem(rv.Index(i), rv.Type().Elem()))
		}
		return out.Interface()
	}
	return value
}

func r106coreOld_cloneApprovalElem(elem reflect.Value, elemType reflect.Type) reflect.Value {
	cloned := r106coreOld_cloneApprovalJSON(elem.Interface())
	if cloned == nil {
		return reflect.Zero(elemType)
	}
	cv := reflect.ValueOf(cloned)
	if cv.Type().AssignableTo(elemType) {
		return cv
	}
	return elem
}

func r106coreOld_cloneUIMessageChunk(in UIMessageChunk) UIMessageChunk {
	if in == nil {
		return nil
	}
	out := make(UIMessageChunk, len(in))
	for key, value := range in {
		out[key] = r106coreOld_cloneUIValue(value)
	}
	return out
}

func r106coreOld_cloneUIValue(value interface{}) interface{} {
	switch v := value.(type) {
	case UIMessageChunk:
		return r106coreOld_cloneUIMessageChunk(v)
	case map[string]interface{}:
		return r106coreOld_cloneUIMessageChunk(UIMessageChunk(v))
	case []UIMessageChunk:
		out := make([]UIMessageChunk, len(v))
		for i, item := range v {
			out[i] = r106coreOld_cloneUIMessageChunk(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = r106coreOld_cloneUIValue(item)
		}
		return out
	default:
		return v
	}
}

func r106coreOld_mergeUIMaps(base, incoming map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, intsafe.AddCap(len(base), len(incoming)))
	for key, value := range base {
		out[key] = r106coreOld_cloneUIValue(value)
	}
	for key, value := range incoming {
		if key == "__proto__" || key == "constructor" || key == "prototype" {
			continue
		}
		if existing, ok := uiJSONObject(out[key]); ok {
			if next, ok := uiJSONObject(value); ok {
				out[key] = r106coreOld_mergeUIMaps(existing, next)
				continue
			}
		}
		out[key] = r106coreOld_cloneUIValue(value)
	}
	return out
}

func r106coreOld_uiValueHasNonFinite(rv reflect.Value, depth int) bool {
	if depth > 512 || !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return math.IsNaN(f) || math.IsInf(f, 0)
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil() && r106coreOld_uiValueHasNonFinite(rv.Elem(), depth+1)
	case reflect.Struct:
		t := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			field := t.Field(i)
			if field.Tag.Get("json") == "-" {
				continue
			}
			if field.IsExported() && r106coreOld_uiValueHasNonFinite(rv.Field(i), depth+1) {
				return true
			}
		}
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if r106coreOld_uiValueHasNonFinite(iter.Value(), depth+1) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if r106coreOld_uiValueHasNonFinite(rv.Index(i), depth+1) {
				return true
			}
		}
	}
	return false
}
