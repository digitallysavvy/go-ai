//go:build goexperiment.jsonv2

package jsonstr

import (
	"encoding/json"
	"reflect"
)

// mapKeysViaEncoder is true where encoding/json writes more map keys than the
// string, integer and encoding.TextMarshaler ones (Go 1.27: a float key, an
// interface key holding a string or an integer) and reports a key it cannot
// write only for a map that has one (an empty bool-keyed map encodes as {}).
// The walk lets encoding/json decide there.
const mapKeysViaEncoder = true

var boolType = reflect.TypeFor[bool]()

// mapKeyFromEncoder is the text encoding/json writes for the map key k, or the
// error it reports for it: a one-entry map of k's type is encoded by it.
func mapKeyFromEncoder(k reflect.Value) (string, error) {
	m := reflect.MakeMapWithSize(reflect.MapOf(k.Type(), boolType), 1)
	m.SetMapIndex(k, reflect.ValueOf(true))
	b, err := json.Marshal(m.Interface())
	if err != nil {
		return "", err
	}
	var one map[string]bool
	if err := json.Unmarshal(b, &one); err != nil {
		return "", err
	}
	for name := range one {
		return name, nil
	}
	return "", &json.UnsupportedTypeError{Type: k.Type()}
}
