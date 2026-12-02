package ai

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r115budget invariant for the canonical writers: a plain tree is never
// rejected at any size, modest sharing is never rejected, a ladder is
// rejected after bounded work.

func r115budgetTreeSize() int {
	if os.Getenv("R115_BIG") != "" {
		return 1_000_000 // 11M values, 362 MB of text
	}
	return 100_000
}

func TestR115budgetCanonicalPlainTreeAccepted(t *testing.T) {
	n := r115budgetTreeSize()
	tree := adversarial.PlainTree(n)
	want := adversarial.PlainTreeText(n)
	got, err := canonicalJSON(tree)
	if err != nil || string(got) != want {
		t.Fatalf("canonicalJSON of a plain tree of %d values: err %v, equal %v", 11*n, err, string(got) == want)
	}
	h1, err := hashFingerprintCanonical(tree)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if h2, _ := hashFingerprintCanonical(adversarial.PlainTree(n)); h1 != h2 {
		t.Fatal("fingerprint of an equal tree differs")
	}
}

func TestR115budgetCanonicalModestSharingAccepted(t *testing.T) {
	for _, c := range []int{100, 1000} {
		obj := adversarial.SharedObject(c)
		one, err := canonicalJSON(obj)
		if err != nil {
			t.Fatal(err)
		}
		want := "[" + strings.TrimSuffix(strings.Repeat(string(one)+",", 1000), ",") + "]"
		got, err := canonicalJSON(adversarial.Places(obj, 1000))
		if err != nil || string(got) != want {
			t.Fatalf("%d-map object from 1,000 places: err %v, equal to the unshared text %v", c, err, string(got) == want)
		}
		// the fingerprint writer has the same text up to its number format
		if _, err := hashFingerprintCanonical(adversarial.Places(obj, 1000)); err != nil {
			t.Fatalf("%d-map object from 1,000 places: fingerprint: %v", c, err)
		}
	}
	// typed: a struct pointer shared from 1,000 places
	node := &adversarial.CorpusNode{V: 1, S: "x"}
	typed := make([]*adversarial.CorpusNode, 1000)
	for i := range typed {
		typed[i] = node
	}
	if _, err := canonicalJSON(typed); err != nil {
		t.Fatalf("typed sharing: %v", err)
	}
}

func TestR115budgetCanonicalLaddersRejectedAfterBoundedWork(t *testing.T) {
	for _, l := range adversarial.Ladders {
		for _, k := range []int{24, 30, 40, 60} {
			v := l.Build(k)
			// each entry point on its own: a rejection costs at most 300 MB
			// (round 115 integrator: the two calls together are about 485 MB
			// under the single 2^22 limit)
			for _, call := range []struct {
				name string
				run  func() error
			}{
				{"canonicalJSON", func() error { _, err := canonicalJSON(v); return err }},
				{"fingerprint", func() error { _, err := hashFingerprintCanonical(v); return err }},
			} {
				var a, b runtime.MemStats
				runtime.ReadMemStats(&a)
				if err := call.run(); !errors.Is(err, errCanonicalJSONTooLarge) {
					t.Fatalf("%s %d levels: %s: %v", l.Name, k, call.name, err)
				}
				runtime.ReadMemStats(&b)
				if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 300*r115integAllocFactor {
					t.Fatalf("%s %d levels: %s allocated %d MB before failing closed", l.Name, k, call.name, mb)
				}
			}
		}
		adversarial.AssertLinearSteps(t, "writeCanonicalJSON", l.Name, 24, 2*cycleguard.WorkLimit, func(levels int) int {
			budget := newCanonicalBudget()
			var buf bytes.Buffer
			if err := writeCanonicalJSON(&buf, l.Build(levels), cycleguard.New(), budget); !errors.Is(err, errCanonicalJSONTooLarge) {
				t.Fatalf("%s %d levels: %v", l.Name, levels, err)
			}
			return budget.Total()
		})
	}
}
