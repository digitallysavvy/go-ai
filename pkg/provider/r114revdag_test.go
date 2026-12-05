package provider

import (
	"runtime"
	"testing"
)

type r114revdagNode struct {
	A, B *r114revdagNode
	V    int
}

// A config that repeats shared containers past the budget is dropped whole
// (never a random part of it), without first building the budget's worth of
// values (the probe counts the repeats after 65,536 values).
func TestR114revdagSerializableConfigDropsASharedLadderWhole(t *testing.T) {
	// round 115: one limit; the memory of a failing call is linear in it, so
	// the test runs at 1/8 of it (the real limit costs about 1.7 GB, see
	// TestR115budgetConfigLadderAtTheRealLimit)
	old := maxConfigWork
	maxConfigWork = old / 8
	defer func() { maxConfigWork = old }()
	n := &r114revdagNode{V: 1}
	for i := 0; i < 40; i++ {
		n = &r114revdagNode{A: n, B: n}
	}
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	got, err := SerializableConfigChecked(map[string]interface{}{"x": n, "y": 1})
	runtime.ReadMemStats(&b)
	if err != ErrConfigTooShared {
		t.Fatalf("err = %v, want ErrConfigTooShared", err)
	}
	if SerializableConfig(map[string]interface{}{"x": n}) != nil {
		t.Fatal("SerializableConfig must drop it too")
	}
	if got != nil {
		t.Fatalf("a shared ladder past the budget must be dropped whole, got %d keys", len(got))
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 300 {
		t.Fatalf("allocated %d MB before failing closed (probe is 65,536 values)", mb)
	}
}

// Modest sharing (one object referenced from 1,000 places) is kept.
func TestR114revdagSerializableConfigKeepsModestSharing(t *testing.T) {
	shared := &r114revdagNode{V: 7}
	list := make([]interface{}, 1000)
	for i := range list {
		list[i] = shared
	}
	if got := SerializableConfig(map[string]interface{}{"items": list}); got == nil || len(got["items"].([]interface{})) != 1000 {
		t.Fatalf("got %v", got)
	}
}

// The sanitizer counts the re-visits itself, so a ladder held through an
// interface or an unexported-embedded struct is counted as well.
func TestR114revdagSerializableConfigCountsInterfaceHeldLadders(t *testing.T) {
	type holder struct{ L, R interface{} }
	var n interface{} = &holder{}
	for i := 0; i < 40; i++ {
		n = &holder{L: n, R: n}
	}
	if _, err := SerializableConfigChecked(map[string]interface{}{"x": n}); err != ErrConfigTooShared {
		t.Fatalf("err = %v", err)
	}
}
