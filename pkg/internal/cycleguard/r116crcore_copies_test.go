package cycleguard

import "testing"

func r116crcoreBurn(c *Copies) {
	dummy := map[string]any{"x": 1}
	for i := 0; i <= copiesAfter; i++ {
		CopyOf(c, dummy)
	}
}

func TestR116crcoreCopiesStartAfterTheProbe(t *testing.T) {
	a := map[string]any{"a": 1}
	out := map[string]any{"copy": true}
	var c Copies
	RecordCopy(&c, a, out) // not on yet: not recorded
	if c.Len() != 0 {
		t.Fatal("recorded before the memo was on")
	}
	if _, ok := CopyOf(&c, a); ok {
		t.Fatal("hit before the memo was on")
	}
	r116crcoreBurn(&c)
	if _, ok := CopyOf(&c, a); ok {
		t.Fatal("hit for a container never recorded")
	}
	RecordCopy(&c, a, out)
	got, ok := CopyOf(&c, a)
	if !ok || got["copy"] != true {
		t.Fatalf("no hit after Record: %v %v", got, ok)
	}
	// an empty map has no identity: never recorded, never hit
	empty := map[string]any{}
	RecordCopy(&c, empty, out)
	if _, ok := CopyOf(&c, empty); ok || c.Len() != 1 {
		t.Fatalf("empty map recorded: len %d", c.Len())
	}
	// a slice window of another length is another container
	s := []any{1, 2, 3}
	RecordCopy(&c, s, []any{"c"})
	if _, ok := CopyOf(&c, s[:2]); ok {
		t.Fatal("a prefix window hit the longer slice")
	}
	if g, ok := CopyOf(&c, s); !ok || g[0] != "c" {
		t.Fatal("slice not recorded")
	}
}

func TestR116crcoreCopiesPairs(t *testing.T) {
	a, b := map[string]any{"a": 1}, map[string]any{"b": 2}
	empty := map[string]any{}
	out := map[string]any{"merged": true}
	var c Copies
	RecordPair(&c, a, b, out)
	if _, ok := PairOf(&c, a, b); ok {
		t.Fatal("pair hit before the memo was on")
	}
	early1, early2 := map[string]any{"e": 1}, map[string]any{"f": 2}
	RecordPair(&c, early1, early2, out) // before the memo is on: never recorded
	r116crcoreBurn(&c)
	if _, ok := PairOf(&c, early1, early2); ok {
		t.Fatal("a pair recorded before the memo was on was found")
	}
	RecordPair(&c, a, b, out)
	if g, ok := PairOf(&c, a, b); !ok || g["merged"] != true {
		t.Fatal("pair not recorded")
	}
	if _, ok := PairOf(&c, b, a); ok {
		t.Fatal("pair is ordered")
	}
	// one side without identity: nothing recorded, nothing found
	RecordPair(&c, empty, b, out)
	RecordPair(&c, a, empty, out)
	if _, ok := PairOf(&c, empty, b); ok {
		t.Fatal("empty left side hit")
	}
	if _, ok := PairOf(&c, a, empty); ok {
		t.Fatal("empty right side hit")
	}
	if len(c.pairs) != 1 {
		t.Fatalf("pairs = %d", len(c.pairs))
	}
}
