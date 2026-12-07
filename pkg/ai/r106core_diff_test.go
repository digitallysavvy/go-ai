package ai

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r106coreStruct struct {
	A int                    `json:"a"`
	B []interface{}          `json:"b,omitempty"`
	C map[string]interface{} `json:"c,omitempty"`
	D *r106coreStruct        `json:"d,omitempty"`
}

// r106coreGen builds a random acyclic value: nested maps, slices, typed
// containers, struct pointers, empty and typed-nil containers, and values
// shared between several places (taken from pool).
func r106coreGen(rng *rand.Rand, depth int, pool []interface{}, withUndef bool) interface{} {
	if depth <= 0 || rng.Intn(6) == 0 {
		switch rng.Intn(14) {
		case 0:
			return nil
		case 1:
			return "str <>&é𝄞"
		case 2:
			return rng.Float64() * 1e6
		case 3:
			return rng.Intn(100)
		case 4:
			return rng.Int63n(1 << 40)
		case 5:
			return json.Number("1.50")
		case 6:
			return true
		case 7:
			return []string{"a", "b"}
		case 8:
			return map[string]string{"k": "v", "a": "b"}
		case 9:
			var m map[string]interface{}
			return m
		case 10:
			return []interface{}{}
		case 11:
			return map[string]interface{}{}
		case 12:
			return uint8(7)
		}
		return float32(1.25)
	}
	if len(pool) > 0 && rng.Intn(4) == 0 {
		return pool[rng.Intn(len(pool))]
	}
	switch rng.Intn(6) {
	case 0, 1:
		m := map[string]interface{}{}
		for i := 0; i < rng.Intn(5); i++ {
			m[fmt.Sprint("k", rng.Intn(9), "\U0001F600"[:rng.Intn(2)*4])] = r106coreGen(rng, depth-1, pool, withUndef)
		}
		return m
	case 2, 3:
		s := make([]interface{}, rng.Intn(5))
		for i := range s {
			if withUndef && rng.Intn(8) == 0 {
				s[i] = jsUndefined{}
				continue
			}
			s[i] = r106coreGen(rng, depth-1, pool, withUndef)
		}
		return s
	case 4:
		return []map[string]interface{}{{"x": r106coreGen(rng, depth-1, pool, withUndef)}, {}}
	}
	return &r106coreStruct{A: rng.Intn(5), B: []interface{}{r106coreGen(rng, depth-1, pool, withUndef)}, C: map[string]interface{}{"c": r106coreGen(rng, depth-1, pool, withUndef)}}
}

func r106coreValues(seed int64, n int, withUndef bool) []interface{} {
	rng := rand.New(rand.NewSource(seed))
	var out []interface{}
	for i := 0; i < n; i++ {
		var pool []interface{}
		for j := 0; j < 3; j++ {
			pool = append(pool, r106coreGen(rng, 3, nil, withUndef))
		}
		out = append(out, r106coreGen(rng, 6, pool, withUndef))
	}
	return out
}

func r106coreErrText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Signature bytes and fingerprints are unchanged for every acyclic value: a
// changed signature breaks approvals in flight.
func TestR106coreCanonicalAndFingerprintMatchOldImplementation(t *testing.T) {
	for i, v := range r106coreValues(1, 3000, true) {
		gotB, gotErr := canonicalJSON(v)
		wantB, wantErr := r106coreOld_canonicalJSON(v)
		if string(gotB) != string(wantB) || r106coreErrText(gotErr) != r106coreErrText(wantErr) {
			t.Fatalf("%d canonicalJSON differs:\n got %s %v\nwant %s %v", i, gotB, gotErr, wantB, wantErr)
		}
		gotH, gotErr := hashFingerprintCanonical(v)
		wantH, wantErr := r106coreOld_hashFingerprintCanonical(v)
		if gotH != wantH || r106coreErrText(gotErr) != r106coreErrText(wantErr) {
			t.Fatalf("%d fingerprint differs: %s %v vs %s %v", i, gotH, gotErr, wantH, wantErr)
		}
	}
	// Sign / verify on a typed input and a shared value.
	shared := map[string]interface{}{"a": []interface{}{1.0, "x"}}
	in := map[string]interface{}{"p": shared, "q": shared, "r": []interface{}{shared}}
	sig, err := SignToolApproval([]byte("k"), "approval", "call", "tool", in)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyToolApprovalSignature([]byte("k"), sig, "approval", "call", "tool", in)
	if err != nil || !ok {
		t.Fatalf("verify: %v %v", ok, err)
	}
}

func r106coreMutate(v interface{}) {
	switch x := v.(type) {
	case map[string]interface{}:
		if x == nil {
			return
		}
		for _, e := range x {
			r106coreMutate(e)
		}
		x["_r106"] = "mutated"
	case UIMessageChunk:
		if x == nil {
			return
		}
		for _, e := range x {
			r106coreMutate(e)
		}
		x["_r106"] = "mutated"
	case []interface{}:
		for i := range x {
			r106coreMutate(x[i])
		}
		if len(x) > 0 {
			x[0] = "mutated"
		}
	case []UIMessageChunk:
		for _, e := range x {
			r106coreMutate(e)
		}
	}
}

// The clones are equal to the old ones and still deep: mutating the copy
// leaves the original as it was.
func TestR106coreClonesMatchOldAndStayDeep(t *testing.T) {
	for i, v := range r106coreValues(2, 2000, false) {
		m, ok := v.(map[string]interface{})
		if !ok {
			m = map[string]interface{}{"v": v}
		}
		want := r106coreOld_cloneSchemaMap(m)
		got := cloneSchemaMap(m)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%d cloneSchemaMap differs", i)
		}
		r106coreMutate(got)
		if !reflect.DeepEqual(m, want) {
			t.Fatalf("%d cloneSchemaMap is not deep", i)
		}

		wantA := r106coreOld_cloneApprovalJSON(m)
		gotA := cloneApprovalJSON(m)
		if !reflect.DeepEqual(gotA, wantA) {
			t.Fatalf("%d cloneApprovalJSON differs", i)
		}
		wantV := r106coreOld_cloneApprovalJSON(v)
		if gotV := cloneApprovalJSON(v); !reflect.DeepEqual(gotV, wantV) {
			t.Fatalf("%d cloneApprovalJSON(value) differs", i)
		}

		chunk := UIMessageChunk(m)
		wantC := r106coreOld_cloneUIMessageChunk(chunk)
		gotC := cloneUIMessageChunk(chunk)
		if !reflect.DeepEqual(gotC, wantC) {
			t.Fatalf("%d cloneUIMessageChunk differs", i)
		}
		if !reflect.DeepEqual(cloneUIValue(v), r106coreOld_cloneUIValue(v)) {
			t.Fatalf("%d cloneUIValue differs", i)
		}
	}
}

func TestR106coreMergeUIMapsMatchesOld(t *testing.T) {
	vals := r106coreValues(3, 2000, false)
	for i := 0; i+1 < len(vals); i += 2 {
		a, ok1 := vals[i].(map[string]interface{})
		b, ok2 := vals[i+1].(map[string]interface{})
		if !ok1 || !ok2 || a == nil || b == nil {
			continue
		}
		// Make the pair overlap so nested merges happen.
		for k, v := range a {
			if _, isMap := v.(map[string]interface{}); isMap {
				b[k] = r106coreGen(rand.New(rand.NewSource(int64(i))), 3, nil, false)
				if rand.Intn(2) == 0 {
					b[k] = map[string]interface{}{"n": v}
				}
			}
		}
		want := r106coreOld_mergeUIMaps(a, b)
		got := mergeUIMaps(a, b)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%d mergeUIMaps differs:\n got %v\nwant %v", i, got, want)
		}
	}
}

type r106coreUIStruct struct {
	N      float64                `json:"n"`
	P      *float64               `json:"p"`
	Hidden *r106coreUIStruct      `json:"-"`
	Items  []interface{}          `json:"items"`
	M      map[string]interface{} `json:"m"`
	Child  *r106coreUIStruct      `json:"child"`
	priv   float64
}

func TestR106coreNonFiniteMatchesOld(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	one := 1.0
	var leaf = []interface{}{1.0, nan, inf, "x", &nan, &one, nil}
	rng := rand.New(rand.NewSource(4))
	shared := &r106coreUIStruct{N: 1, Items: []interface{}{1.0}}
	for i := 0; i < 3000; i++ {
		var build func(d int) interface{}
		build = func(d int) interface{} {
			if d == 0 || rng.Intn(5) == 0 {
				return leaf[rng.Intn(len(leaf))]
			}
			switch rng.Intn(4) {
			case 0:
				return map[string]interface{}{"a": build(d - 1), "b": build(d - 1)}
			case 1:
				return []interface{}{build(d - 1), shared, shared}
			case 2:
				return &r106coreUIStruct{N: rng.Float64(), Items: []interface{}{build(d - 1)}, M: map[string]interface{}{"k": build(d - 1)}, Hidden: shared, priv: nan}
			}
			return r106coreUIStruct{Child: &r106coreUIStruct{N: 2, P: &one}, Items: []interface{}{build(d - 1)}}
		}
		v := build(5)
		got := uiValueHasNonFinite(reflect.ValueOf(v), 0, newR106corePath())
		want := r106coreOld_uiValueHasNonFinite(reflect.ValueOf(v), 0)
		if got != want {
			t.Fatalf("%d uiValueHasNonFinite got %v want %v for %#v", i, got, want, v)
		}
	}
}

func newR106corePath() *cycleguard.Path { return cycleguard.New() }
