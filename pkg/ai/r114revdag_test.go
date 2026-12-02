package ai

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// A typed ladder (pointer / struct) is marshaled by encoding/json before the
// writer's size check runs: the budget must look at it first.
func TestR114revdagCanonicalBudgetCoversTypedLadders(t *testing.T) {
	oldB, oldR := maxCanonicalJSONBytes, maxCanonicalRepeats
	maxCanonicalJSONBytes, maxCanonicalRepeats = 1<<14, 1<<8
	defer func() { maxCanonicalJSONBytes, maxCanonicalRepeats = oldB, oldR }()
	for _, name := range []string{"pointer", "struct"} {
		for _, l := range adversarial.Ladders {
			if l.Name != name {
				continue
			}
			v := l.Build(18) // 2^18 values: well past 16 KiB, repeats > 256
			if _, err := canonicalJSON(v); !errors.Is(err, errCanonicalJSONTooLarge) {
				t.Fatalf("%s canonicalJSON: %v", name, err)
			}
			if _, err := hashFingerprintCanonical(v); !errors.Is(err, errCanonicalJSONTooLarge) {
				t.Fatalf("%s hashFingerprintCanonical: %v", name, err)
			}
			// below the generic budget wrapper too
			if _, err := canonicalJSON(map[string]interface{}{"x": v}); !errors.Is(err, errCanonicalJSONTooLarge) {
				t.Fatalf("%s nested canonicalJSON: %v", name, err)
			}
		}
	}
	// a modest shared config (1,000 uses of a 5-value object) is not rejected
	type cfg struct{ A, B, C, D int }
	shared := &cfg{1, 2, 3, 4}
	list := make([]*cfg, 1000)
	for i := range list {
		list[i] = shared
	}
	maxCanonicalJSONBytes, maxCanonicalRepeats = 1<<10, 1<<20
	if _, err := canonicalJSON(list); err != nil {
		t.Fatalf("modest sharing rejected: %v", err)
	}
}

var r114revdagMarshals atomic.Int64

type r114revdagLeaf struct{}

func (r114revdagLeaf) MarshalJSON() ([]byte, error) {
	r114revdagMarshals.Add(1)
	return []byte("1"), nil
}

type r114revdagNode struct {
	A, B *r114revdagNode
	V    r114revdagLeaf
}

// The check runs BEFORE the marshal: the ladder's JSON text (2^k bytes) must
// never be built (the leaf's MarshalJSON is not called).
func TestR114revdagCanonicalBudgetRunsBeforeTheMarshal(t *testing.T) {
	oldB, oldR := maxCanonicalJSONBytes, maxCanonicalRepeats
	maxCanonicalJSONBytes, maxCanonicalRepeats = 1<<12, 1<<8
	defer func() { maxCanonicalJSONBytes, maxCanonicalRepeats = oldB, oldR }()
	n := &r114revdagNode{}
	for i := 0; i < 16; i++ {
		n = &r114revdagNode{A: n, B: n}
	}
	for name, f := range map[string]func() error{
		"canonicalJSON": func() error { _, err := canonicalJSON(n); return err },
		"fingerprint":   func() error { _, err := hashFingerprintCanonical(n); return err },
	} {
		r114revdagMarshals.Store(0)
		if err := f(); !errors.Is(err, errCanonicalJSONTooLarge) {
			t.Fatalf("%s: %v", name, err)
		}
		if got := r114revdagMarshals.Load(); got != 0 {
			t.Fatalf("%s: marshaled %d leaves before failing closed", name, got)
		}
	}
}
