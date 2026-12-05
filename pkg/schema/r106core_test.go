package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r106coreOldKey is canonicalUniqueItemsKey as it was at 4f4eb4625 (no cycle
// guard).
func r106coreOldKey(value interface{}) (string, error) {
	normalized, err := r106coreOldNormalize(value)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func r106coreOldNormalize(value interface{}) (interface{}, error) {
	if f, ok := toFloat64(value); ok {
		return f, nil
	}
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, nil
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]interface{}, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			normalized, err := r106coreOldNormalize(rv.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("unsupported map key type %s", rv.Type().Key())
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			normalized, err := r106coreOldNormalize(iter.Value().Interface())
			if err != nil {
				return nil, err
			}
			out[iter.Key().String()] = normalized
		}
		return out, nil
	default:
		return value, nil
	}
}

func r106coreValue(rng *rand.Rand, depth int, shared []interface{}) interface{} {
	if depth == 0 || rng.Intn(5) == 0 {
		switch rng.Intn(5) {
		case 0:
			return nil
		case 1:
			return "s"
		case 2:
			return 3
		case 3:
			return float64(3)
		}
		return true
	}
	if len(shared) > 0 && rng.Intn(4) == 0 {
		return shared[rng.Intn(len(shared))]
	}
	if rng.Intn(2) == 0 {
		m := map[string]interface{}{}
		for i := 0; i < rng.Intn(4); i++ {
			m[fmt.Sprint("k", i)] = r106coreValue(rng, depth-1, shared)
		}
		return m
	}
	s := make([]interface{}, rng.Intn(4))
	for i := range s {
		s[i] = r106coreValue(rng, depth-1, shared)
	}
	return s
}

// The uniqueItems key is the old key for every acyclic value (a shared
// sub-value included), a self-referencing element is ErrCycle, and the guard
// costs no second pass over the element (the allocations stay at the old
// count plus the path).
func TestR106coreUniqueItemsKeyMatchesOldAndIsCheap(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 1500; i++ {
		shared := []interface{}{r106coreValue(rng, 2, nil), r106coreValue(rng, 2, nil)}
		v := r106coreValue(rng, 5, shared)
		got, gerr := canonicalUniqueItemsKey(v)
		want, werr := r106coreOldKey(v)
		if got != want || fmt.Sprint(gerr) != fmt.Sprint(werr) {
			t.Fatalf("%d key differs: %q %v vs %q %v", i, got, gerr, want, werr)
		}
	}
	m := map[string]interface{}{"a": 1.0}
	m["self"] = m
	if _, err := canonicalUniqueItemsKey(m); !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("self-referencing element: %v", err)
	}
	wide := map[string]interface{}{}
	for i := 0; i < 60; i++ {
		wide[fmt.Sprint("k", i)] = map[string]interface{}{"x": []interface{}{1.0, "a"}}
	}
	// The count varies by a few between runs (map iteration order changes
	// what grows; more so under -race): compare the lowest of several runs.
	minAllocs := func(f func()) float64 {
		low := testing.AllocsPerRun(20, f)
		for i := 0; i < 7; i++ {
			if a := testing.AllocsPerRun(20, f); a < low {
				low = a
			}
		}
		return low
	}
	newAllocs := minAllocs(func() { _, _ = canonicalUniqueItemsKey(wide) })
	oldAllocs := minAllocs(func() { _, _ = r106coreOldKey(wide) })
	// A second pass over the element (the round-105 per-element HasCycle)
	// adds hundreds; the path itself adds a few, up to 5 under -race.
	if newAllocs > oldAllocs+8 {
		t.Fatalf("guard adds %v allocations over the old %v for one element", newAllocs-oldAllocs, oldAllocs)
	}
}

// cloneJSONValue is the old deep copy for acyclic values (a shared value is
// copied at each place) and the copy is independent of the original.
func TestR106coreCloneJSONValueDeepAndEqual(t *testing.T) {
	rng := rand.New(rand.NewSource(6))
	for i := 0; i < 1500; i++ {
		shared := []interface{}{r106coreValue(rng, 2, nil)}
		v := map[string]interface{}{"v": r106coreValue(rng, 5, shared), "w": shared[0]}
		snap, _ := json.Marshal(v)
		cp := cloneJSONValue(v)
		if got, _ := json.Marshal(cp); string(got) != string(snap) {
			t.Fatalf("%d clone differs", i)
		}
		var mutate func(x interface{})
		mutate = func(x interface{}) {
			switch t := x.(type) {
			case map[string]interface{}:
				for _, e := range t {
					mutate(e)
				}
				t["_m"] = 1.0
			case []interface{}:
				for j := range t {
					mutate(t[j])
					t[j] = "m"
				}
			}
		}
		mutate(cp)
		if got, _ := json.Marshal(v); string(got) != string(snap) {
			t.Fatalf("%d original changed by a change to the copy", i)
		}
	}
}

// Validate / ApplyDefaults still accept a shared value and a recursive
// schema (a tree) and reject a self-referencing value.
func TestR106coreValidateSharedAndRecursiveSchema(t *testing.T) {
	tree := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"v":    map[string]interface{}{"type": "number"},
			"kids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"$ref": "#"}},
		},
		"required": []interface{}{"v"},
	}
	v := NewSimpleJSONSchema(tree).Validator()
	leaf := map[string]interface{}{"v": 1.0}
	shared := map[string]interface{}{"v": 2.0, "kids": []interface{}{leaf, leaf}}
	good := map[string]interface{}{"v": 0.0, "kids": []interface{}{shared, shared}}
	if err := v.Validate(good); err != nil {
		t.Fatalf("shared acyclic tree rejected: %v", err)
	}
	bad := map[string]interface{}{"v": 0.0, "kids": []interface{}{map[string]interface{}{"v": "x"}}}
	if err := v.Validate(bad); err == nil {
		t.Fatal("invalid nested node accepted")
	}
	cyc := map[string]interface{}{"v": 0.0}
	cyc["kids"] = []interface{}{cyc}
	if err := v.Validate(cyc); !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("cyclic value: %v", err)
	}
	if out := ApplyDefaults(good, NewSimpleJSONSchema(tree)); !reflect.DeepEqual(out, good) {
		t.Fatal("ApplyDefaults changed a value with no defaults")
	}
}

func TestR106coreValidateDeepValueIsNotACycle(t *testing.T) {
	var v interface{} = "x"
	for i := 0; i < cycleguard.MaxDepth+5; i++ {
		v = []interface{}{v}
	}
	err := NewSimpleJSONSchema(map[string]interface{}{}).Validator().Validate(v)
	if !errors.Is(err, cycleguard.ErrTooDeep) || errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("got %v, want ErrTooDeep", err)
	}
}
