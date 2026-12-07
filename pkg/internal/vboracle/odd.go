package vboracle

import (
	"encoding/json"
	"math/big"
	"net/netip"
	"net/url"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

// Key marshals itself as text: a map key of a kind JSON cannot write itself.
type Key struct{ A, B int }

// MarshalText makes Key a valid JSON map key.
func (k Key) MarshalText() ([]byte, error) { return []byte("k"), nil }

// Named is an interface type with a method.
type Named interface{ Name() string }

// Impl implements Named.
type Impl struct{ V any }

// Name implements Named.
func (Impl) Name() string { return "impl" }

// HasIface embeds an interface.
type HasIface struct {
	Named
	X any
}

// HasMutex holds a lock and exported members.
type HasMutex struct {
	mu sync.Mutex //nolint:unused // a lock the walkers must not copy or race
	A  any
	B  any
}

// Odd values: kinds outside the alphabet of the model. cyclic reports values
// that contain themselves.
type Odd struct {
	Name   string
	Value  any
	Cyclic bool
}

// OddValues builds the odd kinds. Each call builds fresh values.
func OddValues() []Odd {
	p, q := &Key{1, 2}, &Key{3, 4}
	s := make([]any, 12)
	for i := range s {
		s[i] = float64(i)
	}
	inner := []any{map[string]any{"a": 1}, []any{2}}
	pi := &inner
	ppi := &pi
	self := &SelfBox{}
	self.Next = self
	selfByValue := &SelfBox{}
	selfByValue.Val = []any{selfByValue}
	var sm sync.Map
	sm.Store("a", 1)
	var av atomic.Value
	av.Store([]any{1, 2})
	rv := reflect.ValueOf(map[string]any{"a": 1})
	g := Gen[map[string]any]{map[string]any{"a": 1}, map[string]any{"b": []any{1}}}
	var named Named = Impl{V: []any{1, 2}}
	flat := make([]any, 1_000_000)
	for i := range flat {
		flat[i] = i
	}
	var deep any = "leaf"
	for i := 0; i < 100_000; i++ {
		deep = []any{deep}
	}
	return []Odd{
		{Name: "map any key", Value: map[any]any{"a": 1, 2: []any{1}, Key{1, 2}: "k"}},
		{Name: "map pointer key", Value: map[*Key]any{p: []any{1}, q: map[string]any{"a": 1}}},
		{Name: "map array key", Value: map[[2]int]any{{1, 2}: []any{1}}},
		{Name: "map text key", Value: map[Key]any{{1, 2}: []any{1}, {3, 4}: map[string]any{"a": 1}}},
		{Name: "map struct key", Value: map[struct{ A int }]any{{1}: []any{1}}},
		{Name: "array of arrays", Value: [2][2]any{{[]any{1}, 2}, {map[string]any{"a": 1}, 4}}},
		{Name: "overlapping middles", Value: []any{s[2:5], s[3:8], s[5:5:5], s[0:0], s[:0:0], s[8:12:12], s[2:3:9]}},
		{Name: "pointer to slice of slice", Value: ppi},
		{Name: "pointer to slice of slice (as any)", Value: []any{ppi, ppi}},
		{Name: "self interface pointer", Value: self, Cyclic: true},
		{Name: "self through slice", Value: selfByValue, Cyclic: true},
		{Name: "chan and func next to containers", Value: map[string]any{"c": make(chan int), "f": func() {}, "x": []any{1}}},
		{Name: "reflect.Value", Value: map[string]any{"r": rv, "x": []any{1}}},
		{Name: "time.Time", Value: []any{time.Unix(1, 2), time.Unix(1, 2)}},
		{Name: "big.Int", Value: []any{big.NewInt(1), big.NewInt(1)}},
		{Name: "netip.Addr", Value: []any{netip.MustParseAddr("::1"), netip.MustParseAddr("::1")}},
		{Name: "url.URL", Value: []any{&url.URL{Host: "x"}, url.URL{Host: "y"}}},
		{Name: "RawMessage and Number", Value: []any{json.RawMessage(`{"a":[1,2]}`), json.Number("12")}},
		{Name: "sync.Map", Value: map[string]any{"m": &sm, "x": []any{1}}},
		{Name: "atomic.Value", Value: map[string]any{"v": &av, "x": []any{1}}},
		{Name: "mutex holder", Value: &HasMutex{A: []any{1}, B: map[string]any{"a": 1}}},
		{Name: "generic", Value: []any{g, &g}},
		{Name: "named interface", Value: []any{named, named}},
		{Name: "embedded interface", Value: HasIface{Named: Impl{V: 1}, X: []any{1}}},
		{Name: "anonymous struct", Value: struct {
			A []any
			B map[string]any
		}{[]any{1}, map[string]any{"a": 1}}},
		{Name: "wide flat 1e6", Value: flat},
		{Name: "deep plain 1e5", Value: deep},
	}
}
