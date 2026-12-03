package telemetry

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// Reference implementations: legacyMergeObjects and redactByokValue as they
// were at 4f4eb4625, before the cycle guards.

func r106coreOld_legacyMergeObjects(base, overrides map[string]interface{}) map[string]interface{} {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}
	out := make(map[string]interface{}, len(base)+len(overrides))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overrides {
		bm, bok := out[k].(map[string]interface{})
		om, ook := v.(map[string]interface{})
		if bok && ook {
			out[k] = r106coreOld_legacyMergeObjects(bm, om)
			continue
		}
		out[k] = v
	}
	return out
}

func r106coreOld_redactByokValue(v interface{}) interface{} {
	if list, ok := r106coreAsList(v); ok {
		out := make([]interface{}, len(list))
		for i, item := range list {
			out[i] = r106coreOld_redactByokValue(item)
		}
		return out
	}
	if rec, ok := r106coreAsRecord(v); ok {
		out := make(map[string]interface{}, len(rec))
		for k, item := range rec {
			out[k] = r106coreOld_redactByokValue(item)
		}
		return out
	}
	return redactedToolValue
}

type r106coreTStruct struct {
	A int                    `json:"a"`
	B []interface{}          `json:"b"`
	C map[string]interface{} `json:"c"`
}

func r106coreTGen(rng *rand.Rand, d int, shared []interface{}) interface{} {
	if d == 0 || rng.Intn(5) == 0 {
		switch rng.Intn(7) {
		case 0:
			return nil
		case 1:
			return "secret"
		case 2:
			return float64(rng.Intn(50))
		case 3:
			return rng.Intn(9)
		case 4:
			return true
		case 5:
			return []string{"a", "b"}
		}
		return int64(12)
	}
	if len(shared) > 0 && rng.Intn(4) == 0 {
		return shared[rng.Intn(len(shared))]
	}
	switch rng.Intn(4) {
	case 0, 1:
		m := map[string]interface{}{}
		for i := 0; i < rng.Intn(5); i++ {
			m[fmt.Sprint("k", rng.Intn(4))] = r106coreTGen(rng, d-1, shared)
		}
		return m
	case 2:
		s := make([]interface{}, rng.Intn(4))
		for i := range s {
			s[i] = r106coreTGen(rng, d-1, shared)
		}
		return s
	}
	return &r106coreTStruct{A: rng.Intn(3), B: []interface{}{r106coreTGen(rng, d-1, shared)}, C: map[string]interface{}{"c": r106coreTGen(rng, d-1, shared)}}
}

// r106coreLeaves collects every leaf of a redacted value.
func r106coreLeaves(v interface{}, out *[]interface{}) {
	switch x := v.(type) {
	case map[string]interface{}:
		for _, e := range x {
			r106coreLeaves(e, out)
		}
	case []interface{}:
		for _, e := range x {
			r106coreLeaves(e, out)
		}
	default:
		*out = append(*out, v)
	}
}

// For an acyclic value (shared sub-values included) the redacted copy and
// the merge are the old ones, and every leaf of the copy is the marker.
func TestR106coreRedactAndMergeMatchOldImplementation(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 2000; i++ {
		shared := []interface{}{r106coreTGen(rng, 2, nil), r106coreTGen(rng, 2, nil)}
		v := r106coreTGen(rng, 5, shared)
		got, want := redactByokValue(v), r106coreOld_redactByokValue(v)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%d redactByokValue differs:\n got %v\nwant %v", i, got, want)
		}
		var leaves []interface{}
		r106coreLeaves(got, &leaves)
		for _, l := range leaves {
			if l != redactedToolValue {
				t.Fatalf("%d leaf %v left readable", i, l)
			}
		}
		m, ok := v.(map[string]interface{})
		if !ok {
			m = map[string]interface{}{"v": v}
		}
		w, ok := r106coreTGen(rng, 4, shared).(map[string]interface{})
		if !ok {
			w = map[string]interface{}{"v": shared[0]}
		}
		if g, o := legacyMergeObjects(m, w), r106coreOld_legacyMergeObjects(m, w); !reflect.DeepEqual(g, o) {
			t.Fatalf("%d legacyMergeObjects differs", i)
		}
	}
}

// r106coreAsList / r106coreAsRecord read a value as the JSON list / object it
// encodes to (the reference reader the old redactByokValue used).
func r106coreAsList(v interface{}) ([]interface{}, bool) {
	b, err := json.Marshal(v)
	var out []interface{}
	if err != nil || json.Unmarshal(b, &out) != nil || out == nil {
		return nil, false
	}
	return out, true
}

func r106coreAsRecord(v interface{}) (map[string]interface{}, bool) {
	b, err := json.Marshal(v)
	var out map[string]interface{}
	if err != nil || json.Unmarshal(b, &out) != nil || out == nil {
		return nil, false
	}
	return out, true
}
