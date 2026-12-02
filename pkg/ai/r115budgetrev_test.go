package ai

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Round 115 review. A ladder whose levels hold large strings or map keys is
// rejected by the text it would write: the count of values alone stopped it
// after 590,000 units, which is 590 GB of text for a 1 MiB string at every level.
func TestR115budgetrevCanonicalByteLaddersRejectedBeforeGigabytes(t *testing.T) {
	for name, build := range map[string]func() any{
		"string":      func() any { return adversarial.RevBytes(40, 4<<10) },
		"map key":     func() any { return adversarial.RevKeyBytes(40, 4<<10) },
		"typed field": func() any { return adversarial.RevTypedBytes(40, 4<<10) },
	} {
		v := build()
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		_, err1 := canonicalJSON(v)
		_, err2 := hashFingerprintCanonical(v)
		runtime.ReadMemStats(&b)
		if !errors.Is(err1, errCanonicalJSONTooLarge) || !errors.Is(err2, errCanonicalJSONTooLarge) {
			t.Fatalf("%s: canonical %v, fingerprint %v", name, err1, err2)
		}
		// 256 MiB of text, written twice, plus the growth of two buffers
		if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 2048*r115integAllocFactor {
			t.Fatalf("%s: allocated %d MB before failing closed", name, mb)
		}
	}
}

// Polynomial sharing three levels deep (fan 40, 700,000 values of 7 MB of text)
// and an enum list shared by 5,000 properties are accepted by both writers.
func TestR115budgetrevCanonicalLegitimateSharingAccepted(t *testing.T) {
	for _, c := range adversarial.RevCases() {
		if !c.Accept {
			continue
		}
		v := c.Build()
		if _, err := canonicalJSON(v); err != nil {
			t.Errorf("%s: canonicalJSON: %v", c.Name, err)
		}
		if _, err := hashFingerprintCanonical(v); err != nil {
			t.Errorf("%s: fingerprint: %v", c.Name, err)
		}
	}
}

func TestR115budgetrevCanonicalAdversarialRejected(t *testing.T) {
	for _, c := range adversarial.RevCases() {
		if c.Accept {
			continue
		}
		if _, err := canonicalJSON(c.Build()); !errors.Is(err, errCanonicalJSONTooLarge) {
			t.Errorf("%s: canonicalJSON: %v", c.Name, err)
		}
	}
}

// A cycle mixed into a ladder (the bottom map points back at the top) is an
// error, whichever of the two guards reports it first, and cheaply.
func TestR115budgetrevCanonicalCycleInsideLadder(t *testing.T) {
	top := map[string]any{}
	m := map[string]any{"leaf": 1, "back": top}
	for i := 0; i < 40; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	top["x"] = m
	if _, err := canonicalJSON(top); err == nil {
		t.Fatal("a cyclic ladder was encoded")
	}
	if _, err := hashFingerprintCanonical(top); err == nil {
		t.Fatal("a cyclic ladder was fingerprinted")
	}
}

// Text is work in both writers: a string and a map key of 1 MiB count 16,384
// units each (one per 64 bytes), so a ladder of them is stopped by the text.
func TestR115budgetrevWritersCountText(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	for name, v := range map[string]any{"string": big, "map key": map[string]any{big: 1}} {
		for wname, write := range map[string]func(*bytes.Buffer, *cycleguard.Budget) error{
			"canonical": func(b *bytes.Buffer, l *cycleguard.Budget) error {
				return writeCanonicalJSON(b, v, cycleguard.New(), l)
			},
			"fingerprint": func(b *bytes.Buffer, l *cycleguard.Budget) error {
				return writeFingerprintCanonical(b, v, cycleguard.New(), l)
			},
		} {
			budget := newCanonicalBudget()
			if err := write(&bytes.Buffer{}, budget); err != nil {
				t.Fatal(err)
			}
			if budget.Total() < 1<<14 {
				t.Errorf("%s writer, %s of 1 MiB: %d units, want at least 16384", wname, name, budget.Total())
			}
		}
	}
}
