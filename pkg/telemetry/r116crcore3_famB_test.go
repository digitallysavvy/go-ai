package telemetry

import "encoding/json"

// Holder family B (generated from one template: the JSON key of the
// planted value is "byok"). Each type is a way for a Go value to be held
// whose JSON form differs from its Go field layout: embedded UNEXPORTED
// structs and pointers (one and two levels), exported embedding, unexported
// fields exposed by an accessor / MarshalJSON, named containers.
type r116c3hidB[X any] struct {
	V    X      `json:"byok"`
	Keep string `json:"keep"`
}
type r116c3midB[X any] struct {
	r116c3hidB[X]
	Mid int `json:"mid"`
}
type r116c3midPB[X any] struct {
	*r116c3hidB[X]
	Mid int `json:"mid"`
}
type r116c3Emb1B[X any] struct {
	r116c3hidB[X]
	N int `json:"n"`
}
type r116c3Emb1PB[X any] struct {
	*r116c3hidB[X]
	N int `json:"n"`
}
type r116c3Emb2B[X any] struct {
	r116c3midB[X]
	N int `json:"n"`
}
type r116c3Emb2PB[X any] struct {
	*r116c3midB[X]
	N int `json:"n"`
}
type r116c3Emb2MB[X any] struct {
	r116c3midPB[X]
	N int `json:"n"`
}
type r116c3Emb2PMB[X any] struct {
	*r116c3midPB[X]
	N int `json:"n"`
}
type R116c3PubB[X any] struct {
	V    X      `json:"byok"`
	Keep string `json:"keep"`
}
type r116c3PubPB[X any] struct {
	V    *X     `json:"byok"`
	Keep string `json:"keep"`
}
type r116c3PubAnyB struct {
	V    any    `json:"byok"`
	Keep string `json:"keep"`
}
type r116c3EmbPubB[X any] struct {
	R116c3PubB[X]
	N int `json:"n"`
}
type r116c3PrivB[X any] struct {
	v    X
	Keep string
}

func (p r116c3PrivB[X]) Get() X { return p.v }
func (p r116c3PrivB[X]) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"byok": p.v, "keep": p.Keep})
}

type r116c3NamedSliceB[X any] []X
type r116c3NamedMapB[X any] map[string]X

func r116c3HoldersB[X any](x X) map[string]any {
	var zero X
	p := &x
	emb1 := r116c3Emb1B[X]{r116c3hidB[X]{x, r116c3Keep}, 3}
	emb1p := r116c3Emb1PB[X]{&r116c3hidB[X]{x, r116c3Keep}, 3}
	emb2 := r116c3Emb2B[X]{r116c3midB[X]{r116c3hidB[X]{x, r116c3Keep}, 2}, 3}
	emb2p := r116c3Emb2PB[X]{&r116c3midB[X]{r116c3hidB[X]{x, r116c3Keep}, 2}, 3}
	emb2m := r116c3Emb2MB[X]{r116c3midPB[X]{&r116c3hidB[X]{x, r116c3Keep}, 2}, 3}
	emb2pm := r116c3Emb2PMB[X]{&r116c3midPB[X]{&r116c3hidB[X]{x, r116c3Keep}, 2}, 3}
	pub := R116c3PubB[X]{x, r116c3Keep}
	priv := r116c3PrivB[X]{x, r116c3Keep}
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
		"pub-ptr-field":      r116c3PubPB[X]{p, r116c3Keep},
		"pub-any":            r116c3PubAnyB{x, r116c3Keep},
		"pub-any-ptr":        r116c3PubAnyB{p, r116c3Keep},
		"emb-exported":       r116c3EmbPubB[X]{pub, 3},
		"emb1":               emb1,
		"emb1-ptr":           emb1p,
		"emb2":               emb2,
		"emb2-ptr":           emb2p,
		"emb2-mid-ptr":       emb2m,
		"emb2-both-ptr":      emb2pm,
		"ptr-to-emb1":        &emb1,
		"ptr-to-emb2":        &emb2,
		"emb1-in-slice":      []r116c3Emb1B[X]{emb1},
		"emb1-in-array":      [1]r116c3Emb1B[X]{emb1},
		"emb1-map-value":     map[string]r116c3Emb1B[X]{"k": emb1},
		"emb1p-map-value":    map[string]r116c3Emb1PB[X]{"k": emb1p},
		"emb1-in-any-slice":  []any{emb1},
		"emb1-in-any-ptr":    []any{&emb1},
		"emb1-in-pub-any":    r116c3PubAnyB{emb1, r116c3Keep},
		"emb2-in-map-any":    map[string]any{"k": emb2},
		"emb1-in-named":      r116c3NamedSliceB[r116c3Emb1B[X]]{emb1},
		"named-slice":        r116c3NamedSliceB[X]{x},
		"named-map":          r116c3NamedMapB[X]{"k": x},
		"priv":               priv,
		"priv-ptr":           &priv,
		"priv-in-slice":      []r116c3PrivB[X]{priv},
		"priv-in-any-map":    map[string]any{"k": priv},
		"priv-in-pub":        R116c3PubB[r116c3PrivB[X]]{priv, r116c3Keep},
		"pub-in-priv":        r116c3PrivB[R116c3PubB[X]]{pub, r116c3Keep},
		"emb1-in-priv":       r116c3PrivB[r116c3Emb1B[X]]{emb1, r116c3Keep},
		"ptr-priv-in-emb1":   r116c3Emb1B[*r116c3PrivB[X]]{r116c3hidB[*r116c3PrivB[X]]{&priv, r116c3Keep}, 3},
		"emb1-nil-ptr-field": r116c3Emb1PB[X]{nil, 3},
	}
}
