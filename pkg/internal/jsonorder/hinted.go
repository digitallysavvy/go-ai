package jsonorder

import (
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Hinted is a value that marshals with the object key order of Hint, the
// ordered tree Parse returned for the raw JSON the value was derived from.
// A transform that works on Go maps (a schema sanitizer, for example) loses
// the key order of the raw input; marshaling its result through Hinted brings
// the order back for every key the hint knows, at any depth. Keys the hint
// does not know follow in sorted order. Arrays are matched by index.
//
// providerutils.OrderLike is a thin wrapper over Hinted.
type Hinted struct {
	V    interface{}
	Hint interface{}
}

// MarshalJSON implements json.Marshaler.
func (h Hinted) MarshalJSON() ([]byte, error) {
	// encoding/json walks V first and cannot be interrupted: a value that holds
	// one container through many paths has a JSON text of 2^k bytes, so it is
	// counted before (the one pre-pass beside the encoder that does the walking)
	if cycleguard.JSONExceeds(h.V, cycleguard.WorkLimit) {
		return nil, jsonstr.ErrSharedValueTooLarge
	}
	b, err := jsonstr.StdMarshalRecovering(h.V)
	if err != nil {
		return nil, err
	}
	tree, ok := Parse(b)
	if !ok {
		return b, nil
	}
	return []byte(Stringify(reorder(tree, h.Hint))), nil
}

func reorder(v, hint interface{}) interface{} {
	return reorderWith(v, hint, cycleguard.New().Copies())
}

// reorderWith copies the tree v ordered by hint. A container reached from many
// places with the same hint is copied once (cycleguard.Copies).
func reorderWith(v, hint interface{}, c *cycleguard.Copies) interface{} {
	switch x := v.(type) {
	case *Object:
		h, _ := hint.(*Object)
		if h == nil {
			if got, ok := cycleguard.CopyOf[interface{}](c, x); ok {
				return got
			}
		} else if got, ok := cycleguard.PairOf[interface{}](c, x, h); ok {
			return got
		}
		out := reorderObject(x, h, c)
		if h == nil {
			cycleguard.RecordCopy[interface{}](c, x, out)
		} else {
			cycleguard.RecordPair[interface{}](c, x, h, out)
		}
		return out
	case []interface{}:
		hs, _ := hint.([]interface{})
		if len(hs) == 0 {
			if got, ok := cycleguard.CopyOf[interface{}](c, x); ok {
				return got
			}
		} else if got, ok := cycleguard.PairOf[interface{}](c, x, hs); ok {
			return got
		}
		out := make([]interface{}, len(x))
		for i, e := range x {
			var ch interface{}
			if i < len(hs) {
				ch = hs[i]
			}
			out[i] = reorderWith(e, ch, c)
		}
		if len(hs) == 0 {
			cycleguard.RecordCopy[interface{}](c, x, interface{}(out))
		} else {
			cycleguard.RecordPair[interface{}](c, x, hs, interface{}(out))
		}
		return out
	}
	return v
}

func reorderObject(x, h *Object, c *cycleguard.Copies) *Object {
	out := &Object{vals: make(map[string]interface{}, len(x.keys))}
	seen := make(map[string]bool, len(x.keys))
	if h != nil {
		for _, k := range h.keys {
			if _, ok := x.vals[k]; ok && !seen[k] {
				seen[k] = true
				out.keys = append(out.keys, k)
			}
		}
	}
	rest := make([]string, 0, len(x.keys))
	for _, k := range x.keys {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	out.keys = JSKeyOrder(append(out.keys, rest...))
	for _, k := range out.keys {
		var ch interface{}
		if h != nil {
			ch = h.vals[k]
		}
		out.vals[k] = reorderWith(x.vals[k], ch, c)
	}
	return out
}

// Get walks an ordered tree from Parse by object keys and returns the value at
// the path.
func Get(v interface{}, path ...string) (interface{}, bool) {
	for _, k := range path {
		o, ok := v.(*Object)
		if !ok {
			return nil, false
		}
		v, ok = o.vals[k]
		if !ok {
			return nil, false
		}
	}
	return v, true
}
