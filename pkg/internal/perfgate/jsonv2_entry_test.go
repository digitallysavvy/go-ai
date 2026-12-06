package perfgate

import "testing"

// A measurement on a build whose encoder is encoding/json/v2 is written next
// to the row's own numbers, never over them, and only when it differs from
// them by more than the gate tolerates; a build on the old encoder reads the
// row's own numbers whatever the override says.
func TestJSONv2OverrideIsSparseAndKeepsTheBaseNumbers(t *testing.T) {
	base := Entry{Allocs: 1000, Bytes: 100000, RaceAllocs: 1100, RaceBytes: 150000}

	same := base
	setJSONv2(&same, Sample{Allocs: 1005, Bytes: 100100})
	if same != base {
		t.Fatalf("a measurement inside the limits left an override: %+v", same)
	}

	more := base
	setJSONv2(&more, Sample{Allocs: 2000, Bytes: 100100})
	if more.Allocs != 1000 || more.Bytes != 100000 || more.RaceAllocs != 1100 {
		t.Fatalf("the row's own numbers changed: %+v", more)
	}
	if more.JSONv2 == nil || more.JSONv2.Allocs != 2000 || more.JSONv2.Bytes != 100000 || more.JSONv2.RaceAllocs != 1100 {
		t.Fatalf("override = %+v, want 2000 allocs and the base bytes / race numbers", more.JSONv2)
	}
	if a, b := entryForBuild(more, true); a != 2000 || b != 100000 {
		t.Fatalf("v2 build reads %v allocs %v bytes, want 2000 / 100000", a, b)
	}
	if a, b := entryForBuild(more, false); a != 1000 || b != 100000 {
		t.Fatalf("old-encoder build reads %v allocs %v bytes, want 1000 / 100000", a, b)
	}

	// Back inside the limits: the override goes away.
	back := more
	setJSONv2(&back, Sample{Allocs: 1000, Bytes: 100000})
	if !RaceEnabled && back.JSONv2 != nil {
		t.Fatalf("a measurement back inside the limits kept the override: %+v", back.JSONv2)
	}
}
