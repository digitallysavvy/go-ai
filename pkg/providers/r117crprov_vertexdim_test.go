package providers_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

// Round 117 CR (crprov item 4, round-116 CR-6): a fraction (or NaN / Inf /
// out-of-range number) as googleVertex outputDimensionality is an error with
// zero requests; a whole number still reaches the wire.
func TestR117crprovVertexEmbeddingOutputDimensionalityFraction(t *testing.T) {
	rig, err := r116newRig("googlevertex")
	if err != nil {
		t.Fatal(err)
	}
	defer rig.stop()
	m := confModel(rig.p, "googlevertex", "embedding")
	if m == nil {
		t.Fatal("no embedding model")
	}
	run := func(fam string, v interface{}) (int, string, error) {
		rig.srv.mu.Lock()
		rig.srv.reqs = nil
		rig.srv.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, err := confCallModel(ctx, m, confCell{Kind: "embedding", Method: "embed"}, confCall{po: map[string]interface{}{fam: map[string]interface{}{"outputDimensionality": v}}})
		return len(rig.srv.Requests()), confBodies(rig.srv.Requests()), err
	}
	for _, fam := range []string{"googleVertex", "vertex", "google"} {
		if reqs, body, _ := run(fam, 8.0); reqs != 1 || !strings.Contains(body, "outputDimensionality") {
			t.Errorf("%s: a whole outputDimensionality must reach the wire (requests=%d body=%s)", fam, reqs, body)
		}
		for _, bad := range []interface{}{2.5, math.NaN(), math.Inf(1), 1e300, float32(0.5)} {
			if reqs, _, err := run(fam, bad); err == nil || reqs != 0 {
				t.Errorf("%s: outputDimensionality %v: err=%v requests=%d, want an error and zero requests", fam, bad, err, reqs)
			}
		}
	}
}
