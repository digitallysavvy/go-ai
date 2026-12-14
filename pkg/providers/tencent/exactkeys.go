package tencent

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// unmarshalExactKeys decodes data into v like json.Unmarshal, except that
// object keys match the struct fields' json names exactly. encoding/json
// matches keys case-insensitively, so {"Mode": ...} would set the mode field;
// a zod object treats that key as unknown (stripped, or passed through by a
// looseObject), never as the declared one. Undeclared keys are dropped before
// the decode, at every nesting level the Go type describes.
func unmarshalExactKeys(data []byte, v interface{}) error {
	rt := reflect.TypeOf(v)
	if rt == nil || rt.Kind() != reflect.Pointer {
		return jsonstr.StdUnmarshal(data, v)
	}
	return jsonstr.StdUnmarshal(exactKeysFilter(data, rt.Elem()), v)
}

var jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

// exactKeysFilter returns raw reduced, recursively, to the members that the
// Go type t declares by their exact json name. Values it cannot interpret are
// returned unchanged for json.Unmarshal to accept or reject.
func exactKeysFilter(raw json.RawMessage, t reflect.Type) json.RawMessage {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(jsonUnmarshalerType) {
		return raw
	}
	switch t.Kind() {
	case reflect.Struct:
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil || members == nil {
			return raw
		}
		fields := exactKeysFields(t)
		kept := make(map[string]json.RawMessage, len(members))
		for k, val := range members {
			if ft, ok := fields[k]; ok {
				kept[k] = exactKeysFilter(val, ft)
			}
		}
		out, err := json.Marshal(kept)
		if err != nil {
			return raw
		}
		return out
	case reflect.Slice, reflect.Array:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || items == nil {
			return raw
		}
		for i := range items {
			items[i] = exactKeysFilter(items[i], t.Elem())
		}
		out, err := json.Marshal(items)
		if err != nil {
			return raw
		}
		return out
	case reflect.Map:
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil || members == nil {
			return raw
		}
		for k := range members {
			members[k] = exactKeysFilter(members[k], t.Elem())
		}
		out, err := json.Marshal(members)
		if err != nil {
			return raw
		}
		return out
	}
	return raw
}

// exactKeysFields maps each json name a struct type declares to its field type
// (embedded structs without a tag are flattened).
func exactKeysFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				for k, v := range exactKeysFields(ft) {
					if _, dup := out[k]; !dup {
						out[k] = v
					}
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}
