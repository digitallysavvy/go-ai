package assemblyai

import (
	"encoding/json"
	"reflect"
	"strings"
)

// unmarshalExactKeys is json.Unmarshal with exact (case-sensitive) key
// matching for struct fields. encoding/json matches object keys to struct
// fields case-insensitively, so {"Seed": 1} would fill a `json:"seed"` field;
// the TS zod schemas match keys exactly and strip an unknown key. The members
// whose key is not exactly a field name are dropped (at every nesting level
// that decodes into a struct), then the rest decodes as usual. Values decoded
// into maps, interfaces, json.RawMessage or types with their own UnmarshalJSON
// are left alone.
func unmarshalExactKeys(data []byte, dst interface{}) error {
	t := reflect.TypeOf(dst)
	if t == nil {
		return json.Unmarshal(data, dst)
	}
	return json.Unmarshal(pruneExactKeys(data, t), dst)
}

var jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func pruneExactKeys(raw json.RawMessage, t reflect.Type) json.RawMessage {
	for t.Kind() == reflect.Pointer {
		if t.Implements(jsonUnmarshalerType) {
			return raw
		}
		t = t.Elem()
	}
	if t.Implements(jsonUnmarshalerType) || reflect.PointerTo(t).Implements(jsonUnmarshalerType) {
		return raw
	}
	switch t.Kind() {
	case reflect.Struct:
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil || members == nil {
			return raw
		}
		fields := exactKeyFields(t)
		kept := make(map[string]json.RawMessage, len(members))
		for k, v := range members {
			if ft, ok := fields[k]; ok {
				kept[k] = pruneExactKeys(v, ft)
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
			items[i] = pruneExactKeys(items[i], t.Elem())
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
		for k, v := range members {
			members[k] = pruneExactKeys(v, t.Elem())
		}
		out, err := json.Marshal(members)
		if err != nil {
			return raw
		}
		return out
	}
	return raw
}

// exactKeyFields lists the JSON member names of struct type t (embedded
// structs flattened, as encoding/json does) with the field's type.
func exactKeyFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if _, dup := out[name]; !dup {
				out[name] = f.Type
			}
		}
	}
	walk(t)
	return out
}
