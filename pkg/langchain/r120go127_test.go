package langchain

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func r120go127Tree(rng *rand.Rand, depth int) interface{} {
	if depth <= 0 {
		switch rng.Intn(7) {
		case 0:
			return nil
		case 1:
			return rng.Intn(2) == 0
		case 2:
			return float64(rng.Intn(1000)) / 8
		case 3:
			return int64(rng.Intn(100)) - 50
		case 4:
			return json.Number("12.5")
		case 5:
			return "a<b>& é\"\\\n"
		}
		return "plain"
	}
	switch rng.Intn(3) {
	case 0:
		m := map[string]interface{}{}
		for i := rng.Intn(4); i >= 0; i-- {
			m[string(rune('a'+rng.Intn(6)))+"<"] = r120go127Tree(rng, depth-1)
		}
		return m
	case 1:
		s := make([]interface{}, rng.Intn(4))
		for i := range s {
			s[i] = r120go127Tree(rng, depth-1)
		}
		return s
	}
	return r120go127Tree(rng, 0)
}

// The text written for a value past the encoder's nesting limit is the text
// jsonstr.Marshal writes for it, on every release.
func TestR120go127StableJSONWalkWritesWhatTheEncoderWrites(t *testing.T) {
	rng := rand.New(rand.NewSource(120))
	for i := 0; i < 3000; i++ {
		v := normalizeForStableJSON(r120go127Tree(rng, rng.Intn(6)))
		want, err := jsonstr.Marshal(v)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		var b strings.Builder
		if !writeStableJSON(&b, v) || b.String() != string(want) {
			t.Fatalf("case %d: walk %q, encoder %q", i, b.String(), want)
		}
	}
	var b strings.Builder
	if writeStableJSON(&b, func() {}) || writeStableJSON(&b, map[string]interface{}{"f": make(chan int)}) {
		t.Fatal("an unencodable value was written")
	}
}
