package providers_test

// Round 118: googlevertex embedding outputDimensionality, value pool x family
// key. Reference: null / absent: one request, no dimension; a whole number in
// the double range (any Go numeric type, typed numbers, json.Number): one
// request carrying the same integer; a fraction, NaN, Inf, a number beyond
// 2^53 as a float, or any non-number JSON kind: an error with zero requests.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestR118providersVertexOutputDimensionalityPool(t *testing.T) {
	type D int
	type F float64
	type S string
	var nilPtr *int
	var nilMap map[string]interface{}
	one := 8
	type c struct {
		name string
		v    interface{}
		want string // "ok:<n>", "null", "err"
	}
	cases := []c{
		{"nil", nil, "err"}, {"typed-nil-ptr", nilPtr, "null"}, {"typed-nil-map", nilMap, "null"},
		{"int", 8, "ok:8"}, {"int8", int8(8), "ok:8"}, {"int64", int64(8), "ok:8"}, {"uint", uint(8), "ok:8"}, {"uint64", uint64(8), "ok:8"},
		{"float64", 8.0, "ok:8"}, {"float32", float32(8), "ok:8"}, {"typed-int", D(8), "ok:8"}, {"typed-float", F(8), "ok:8"},
		{"ptr-int", &one, "ok:8"}, {"json-number", json.Number("8"), "ok:8"}, {"json-number-float-whole", json.Number("8.0"), "ok:8"},
		{"json-number-exp", json.Number("8e0"), "ok:8"}, {"zero", 0, "ok:0"}, {"negative", -8, "ok:-8"},
		{"fraction", 8.5, "err"}, {"float32-fraction", float32(0.5), "err"}, {"json-number-fraction", json.Number("8.5"), "err"},
		{"nan", math.NaN(), "err"}, {"inf", math.Inf(1), "err"}, {"neg-inf", math.Inf(-1), "err"}, {"huge-float", 1e300, "err"},
		{"json-number-huge", json.Number("1e300"), "err"}, {"json-number-bad", json.Number("x"), "err"},
		{"string", "8", "err"}, {"typed-string", S("8"), "err"}, {"bool", true, "err"}, {"list", []interface{}{8}, "err"}, {"object", map[string]interface{}{"a": 8}, "err"},
	}
	rig, err := r116newRig("googlevertex")
	if err != nil {
		t.Fatal(err)
	}
	defer rig.stop()
	m := confModel(rig.p, "googlevertex", "embedding")
	if m == nil {
		t.Fatal("no embedding model")
	}
	cells := 0
	for _, fam := range []string{"googleVertex", "vertex", "google"} {
		for _, cs := range cases {
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, cerr := confCallModel(ctx, m, confCell{Kind: "embedding", Method: "embed"}, confCall{po: map[string]interface{}{fam: map[string]interface{}{"outputDimensionality": cs.v}}})
			cancel()
			reqs := rig.srv.Requests()
			body := confBodies(reqs)
			cells++
			switch {
			case cs.want == "err":
				if cerr == nil || len(reqs) != 0 {
					t.Errorf("%s %s: want error and zero requests; err=%v requests=%d", fam, cs.name, cerr != nil, len(reqs))
				}
			case len(reqs) != 1:
				t.Errorf("%s %s: want one request; requests=%d err=%v", fam, cs.name, len(reqs), cerr)
			case cs.want == "null":
				if strings.Contains(body, "outputDimensionality") {
					t.Errorf("%s %s: a null dimension reached the wire: %s", fam, cs.name, body)
				}
			default:
				n := strings.TrimPrefix(cs.want, "ok:")
				if !strings.Contains(body, fmt.Sprintf(`"outputDimensionality":%s`, n)) {
					t.Errorf("%s %s: want outputDimensionality %s on the wire: %s", fam, cs.name, n, body)
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}
