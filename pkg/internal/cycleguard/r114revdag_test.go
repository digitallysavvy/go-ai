package cycleguard

import (
	"encoding/json"
	"testing"
)

type r114revdagInner struct {
	L *r114revdagLevel
	R *r114revdagLevel
}

// r114revdagLevel holds its two children through an embedded UNEXPORTED
// struct: encoding/json writes the promoted exported fields L and R.
type r114revdagLevel struct {
	r114revdagInner
	N int
}

type r114revdagPtrLevel struct {
	*r114revdagInner2
	N int
}
type r114revdagInner2 struct {
	L *r114revdagPtrLevel
	R *r114revdagPtrLevel
}

func r114revdagLadder(k int) *r114revdagLevel {
	l := &r114revdagLevel{N: 1}
	for i := 0; i < k; i++ {
		l = &r114revdagLevel{r114revdagInner: r114revdagInner{L: l, R: l}}
	}
	return l
}

func TestR114revdagSharedRepeatsSeesEmbeddedUnexportedStruct(t *testing.T) {
	v := r114revdagLadder(12)
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 10000 {
		t.Fatalf("json form only %d bytes: the fixture does not repeat", len(b))
	}
	if got := SharedRepeats(v, 1000); got <= 1000 {
		t.Fatalf("SharedRepeats = %d for a 12-level ladder (json %d bytes) behind an embedded unexported struct, want > 1000", got, len(b))
	}
	if got := ExpandedSize(v, 1000); got <= 1000 {
		t.Fatalf("ExpandedSize = %d, want > 1000", got)
	}
}

func TestR114revdagSharedRepeatsSeesEmbeddedUnexportedPointer(t *testing.T) {
	l := &r114revdagPtrLevel{r114revdagInner2: &r114revdagInner2{}, N: 1}
	for i := 0; i < 12; i++ {
		l = &r114revdagPtrLevel{r114revdagInner2: &r114revdagInner2{L: l, R: l}}
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if got := SharedRepeats(l, 1000); got <= 1000 {
		t.Fatalf("SharedRepeats = %d (json %d bytes), want > 1000", got, len(b))
	}
}

// The saturating addition of expandedCounter.add, isolated over int32 (a 32-bit
// int): `a > limit-b` never wraps for a, b in [0, limit+1] and limit < 2^31-1
// (the 386 / arm runs cannot execute on the development machine).
func r114revdagAdd32(a, b, limit int32) int32 {
	if a > limit-b {
		return limit + 1
	}
	return a + b
}

func TestR114revdagSaturatingAddFitsInt32(t *testing.T) {
	for _, limit := range []int32{0, 1, 100, 1<<20 - 1, 1<<30 - 1, 1<<31 - 2} {
		pts := []int32{0, 1, limit / 2, limit - 1, limit, limit + 1}
		for _, a := range pts {
			for _, b := range pts {
				if a < 0 || b < 0 {
					continue
				}
				got := r114revdagAdd32(a, b, limit)
				want := int64(a) + int64(b)
				if want > int64(limit) {
					want = int64(limit) + 1
				}
				if int64(got) != want {
					t.Fatalf("add32(%d,%d,limit %d) = %d, want %d", a, b, limit, got, want)
				}
			}
		}
	}
}

// A 60-level ladder (2^60 values) saturates at the limit without overflow for
// a limit near the 32-bit maximum.
func TestR114revdagLadderSaturatesNearInt32Max(t *testing.T) {
	m := map[string]any{"leaf": 1}
	for i := 0; i < 60; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	const limit = 1<<31 - 2
	if got := ExpandedSize(m, limit); got != limit+1 {
		t.Fatalf("ExpandedSize = %d", got)
	}
	if got := SharedRepeats(m, limit); got != limit+1 {
		t.Fatalf("SharedRepeats = %d", got)
	}
}
