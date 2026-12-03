package providerutils

import (
	"encoding/json"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// StringifyOrdered is JSON.stringify for a request body that TS builds as an
// object literal: a Go map has no key order, so orders lists the JS insertion
// order per object path ("" is the root, "voice" a root key, "a.b" a nested
// one; an array element shares its array's path). Listed keys come first in that order; keys the list does not name
// (user-supplied options, whose order a Go map cannot carry) follow sorted.
// HTML characters stay literal like JSON.stringify.
func StringifyOrdered(v interface{}, orders map[string][]string) string {
	return jsonorder.Stringify(orderTree(v, "", orders, cycleguard.New()))
}

// StringifyOrderedErr is StringifyOrdered for a request that goes on the
// wire: a value that cannot be encoded (a map or slice that contains itself, a
// channel, a function) is an error naming the key path, never a hole or a
// null in the body. StringifyOrdered keeps its text for a value that is only
// displayed.
func StringifyOrderedErr(v interface{}, orders map[string][]string) (string, error) {
	// A value that holds one container through many paths expands to 2^k
	// nodes in the ordered copy: over the work budget it is an error, never a
	// hang (the same rule as every other walker over caller values).
	if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
		return "", fmt.Errorf("request body value is too large: its JSON form repeats shared values")
	}
	var bad error
	tree := orderTreeChecked(v, "", orders, cycleguard.New(), &bad)
	if bad != nil {
		return "", bad
	}
	return jsonorder.Stringify(tree), nil
}

// orderTreeChecked is orderTree that records the first value it cannot encode.
func orderTreeChecked(v interface{}, path string, orders map[string][]string, p *cycleguard.Path, bad *error) interface{} {
	if *bad != nil {
		return nil
	}
	ref, err := p.Enter(v)
	if err != nil {
		*bad = fmt.Errorf("request body %s: %w", pathLabel(path), err)
		return nil
	}
	defer p.Leave(ref)
	switch x := v.(type) {
	case nil, string, bool, float64, float32, int, int32, int64, uint, uint32, uint64, json.Number, *jsonorder.Object:
		return v
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = orderTreeChecked(e, path, orders, p, bad)
		}
		return out
	case []map[string]interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = orderTreeChecked(e, path, orders, p, bad)
		}
		return out
	case map[string]interface{}:
		obj := jsonorder.New()
		seen := map[string]bool{}
		for _, k := range orders[path] {
			if val, ok := x[k]; ok {
				seen[k] = true
				obj.Set(k, orderTreeChecked(val, joinPath(path, k), orders, p, bad))
			}
		}
		rest := map[string]interface{}{}
		for k, val := range x {
			if !seen[k] {
				rest[k] = val
			}
		}
		for _, k := range jsonorder.FromMap(rest).Keys() {
			obj.Set(k, orderTreeChecked(rest[k], joinPath(path, k), orders, p, bad))
		}
		return obj
	}
	// Any other value is written by the encoder as one piece: it must encode.
	if _, err := jsonstr.Marshal(v); err != nil {
		*bad = fmt.Errorf("request body %s: %w", pathLabel(path), err)
		return nil
	}
	return v
}

func pathLabel(path string) string {
	if path == "" {
		return "value"
	}
	return path
}

func orderTree(v interface{}, path string, orders map[string][]string, p *cycleguard.Path) interface{} {
	// A container that contains itself is handed back as it is: jsonorder
	// writes the repeating member as null.
	ref, err := p.Enter(v)
	if err != nil {
		return v
	}
	defer p.Leave(ref)
	switch x := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = orderTree(e, path, orders, p)
		}
		return out
	case []map[string]interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = orderTree(e, path, orders, p)
		}
		return out
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return v
	}
	obj := jsonorder.New()
	seen := map[string]bool{}
	for _, k := range orders[path] {
		if val, ok := m[k]; ok {
			seen[k] = true
			obj.Set(k, orderTree(val, joinPath(path, k), orders, p))
		}
	}
	rest := map[string]interface{}{}
	for k, val := range m {
		if !seen[k] {
			rest[k] = val
		}
	}
	for _, k := range jsonorder.FromMap(rest).Keys() {
		obj.Set(k, orderTree(rest[k], joinPath(path, k), orders, p))
	}
	return obj
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
