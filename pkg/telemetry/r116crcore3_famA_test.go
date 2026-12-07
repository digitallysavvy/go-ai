package telemetry

import "encoding/json"

// Holder family A (generated from one template: the JSON key of the
// planted value is "tools"). Each type is a way for a Go value to be held
// whose JSON form differs from its Go field layout: embedded UNEXPORTED
// structs and pointers (one and two levels), exported embedding, unexported
// fields exposed by an accessor / MarshalJSON, named containers.
type r116c3hidA[X any] struct {
	V    X      `json:"tools"`
	Keep string `json:"keep"`
}
type r116c3midA[X any] struct {
	r116c3hidA[X]
	Mid int `json:"mid"`
}
type r116c3midPA[X any] struct {
	*r116c3hidA[X]
	Mid int `json:"mid"`
}
type r116c3Emb1A[X any] struct {
	r116c3hidA[X]
	N int `json:"n"`
}
type r116c3Emb1PA[X any] struct {
	*r116c3hidA[X]
	N int `json:"n"`
}
type r116c3Emb2A[X any] struct {
	r116c3midA[X]
	N int `json:"n"`
}
type r116c3Emb2PA[X any] struct {
	*r116c3midA[X]
	N int `json:"n"`
}
type r116c3Emb2MA[X any] struct {
	r116c3midPA[X]
	N int `json:"n"`
}
type r116c3Emb2PMA[X any] struct {
	*r116c3midPA[X]
	N int `json:"n"`
}
type R116c3PubA[X any] struct {
	V    X      `json:"tools"`
	Keep string `json:"keep"`
}
type r116c3PubPA[X any] struct {
	V    *X     `json:"tools"`
	Keep string `json:"keep"`
}
type r116c3PubAnyA struct {
	V    any    `json:"tools"`
	Keep string `json:"keep"`
}
type r116c3EmbPubA[X any] struct {
	R116c3PubA[X]
	N int `json:"n"`
}
type r116c3PrivA[X any] struct {
	v    X
	Keep string
}

func (p r116c3PrivA[X]) Get() X { return p.v }
func (p r116c3PrivA[X]) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"tools": p.v, "keep": p.Keep})
}

type r116c3NamedSliceA[X any] []X
type r116c3NamedMapA[X any] map[string]X

const r116c3Keep = "keepme-non-credential"

func r116c3HoldersA[X any](x X) map[string]any {
	var zero X
	p := &x
	emb1 := r116c3Emb1A[X]{r116c3hidA[X]{x, r116c3Keep}, 3}
	emb1p := r116c3Emb1PA[X]{&r116c3hidA[X]{x, r116c3Keep}, 3}
	emb2 := r116c3Emb2A[X]{r116c3midA[X]{r116c3hidA[X]{x, r116c3Keep}, 2}, 3}
	emb2p := r116c3Emb2PA[X]{&r116c3midA[X]{r116c3hidA[X]{x, r116c3Keep}, 2}, 3}
	emb2m := r116c3Emb2MA[X]{r116c3midPA[X]{&r116c3hidA[X]{x, r116c3Keep}, 2}, 3}
	emb2pm := r116c3Emb2PMA[X]{&r116c3midPA[X]{&r116c3hidA[X]{x, r116c3Keep}, 2}, 3}
	pub := R116c3PubA[X]{x, r116c3Keep}
	priv := r116c3PrivA[X]{x, r116c3Keep}
	return map[string]any{
		"value":              x,
		"ptr":                p,
		"ptr-to-ptr":         &p,
		"slice":              []X{x},
		"array1":             [1]X{x},
		"array2":             [2]X{zero, x},
		"slice-of-slice":     [][]X{{x}},
		"map-value":          map[string]X{"k": x},
		"map-ptr":            map[string]*X{"k": p},
		"map-int-key":        map[int]X{1: x},
		"any-slice":          []any{x},
		"any-slice-ptr":      []any{p},
		"any-map":            map[string]any{"k": x},
		"any-map-ptr":        map[string]any{"k": p},
		"pub":                pub,
		"pub-ptr":            &pub,
		"pub-ptr-field":      r116c3PubPA[X]{p, r116c3Keep},
		"pub-any":            r116c3PubAnyA{x, r116c3Keep},
		"pub-any-ptr":        r116c3PubAnyA{p, r116c3Keep},
		"emb-exported":       r116c3EmbPubA[X]{pub, 3},
		"emb1":               emb1,
		"emb1-ptr":           emb1p,
		"emb2":               emb2,
		"emb2-ptr":           emb2p,
		"emb2-mid-ptr":       emb2m,
		"emb2-both-ptr":      emb2pm,
		"ptr-to-emb1":        &emb1,
		"ptr-to-emb2":        &emb2,
		"emb1-in-slice":      []r116c3Emb1A[X]{emb1},
		"emb1-in-array":      [1]r116c3Emb1A[X]{emb1},
		"emb1-map-value":     map[string]r116c3Emb1A[X]{"k": emb1},
		"emb1p-map-value":    map[string]r116c3Emb1PA[X]{"k": emb1p},
		"emb1-in-any-slice":  []any{emb1},
		"emb1-in-any-ptr":    []any{&emb1},
		"emb1-in-pub-any":    r116c3PubAnyA{emb1, r116c3Keep},
		"emb2-in-map-any":    map[string]any{"k": emb2},
		"emb1-in-named":      r116c3NamedSliceA[r116c3Emb1A[X]]{emb1},
		"named-slice":        r116c3NamedSliceA[X]{x},
		"named-map":          r116c3NamedMapA[X]{"k": x},
		"priv":               priv,
		"priv-ptr":           &priv,
		"priv-in-slice":      []r116c3PrivA[X]{priv},
		"priv-in-any-map":    map[string]any{"k": priv},
		"priv-in-pub":        R116c3PubA[r116c3PrivA[X]]{priv, r116c3Keep},
		"pub-in-priv":        r116c3PrivA[R116c3PubA[X]]{pub, r116c3Keep},
		"emb1-in-priv":       r116c3PrivA[r116c3Emb1A[X]]{emb1, r116c3Keep},
		"ptr-priv-in-emb1":   r116c3Emb1A[*r116c3PrivA[X]]{r116c3hidA[*r116c3PrivA[X]]{&priv, r116c3Keep}, 3},
		"emb1-nil-ptr-field": r116c3Emb1PA[X]{nil, 3},
	}
}
