package adversarial

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The corpus is deterministic per seed, varies across seeds, and the plain
// tree text is the JSON of the tree (sorted keys).
func TestR115budgetCorpusShape(t *testing.T) {
	distinct := map[string]bool{}
	for seed := int64(0); seed < CorpusSeeds; seed++ {
		a, b := Corpus(seed), Corpus(seed)
		ja, err1 := json.Marshal(a)
		jb, err2 := json.Marshal(b)
		if err1 != nil || err2 != nil || string(ja) != string(jb) {
			t.Fatalf("seed %d: not deterministic (%v %v)", seed, err1, err2)
		}
		distinct[string(ja)] = true
		if _, ok := CorpusPlain(seed).(map[string]any); !ok {
			t.Fatalf("seed %d: plain corpus is not a map", seed)
		}
		s, v := CorpusSchema(seed)
		if s["type"] != "object" || v == nil {
			t.Fatalf("seed %d: schema corpus", seed)
		}
	}
	if len(distinct) < CorpusSeeds/2 {
		t.Fatalf("only %d distinct corpus values of %d seeds", len(distinct), CorpusSeeds)
	}
	b, _ := json.Marshal(PlainTree(3))
	if string(b) != PlainTreeText(3) {
		t.Fatalf("PlainTreeText = %s, json = %s", PlainTreeText(3), b)
	}
	if o := SharedObject(5); len(o) != 5 || !reflect.DeepEqual(Places(o, 3)[2], o) {
		t.Fatal("SharedObject / Places")
	}
}
