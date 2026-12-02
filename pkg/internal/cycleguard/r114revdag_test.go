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
