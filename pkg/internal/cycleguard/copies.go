package cycleguard

import (
	"reflect"
	"sync/atomic"
)

// Copies is the memo of a cloning or merging walk: the copy of each container
// (a non-empty map or slice, a non-nil pointer) the walk has finished, by the
// identity of the original. A clone that asks it before it copies a container
// and records the result after is linear in the distinct containers, however
// often a value is shared, and the copy aliases internally exactly where the
// original did (a container held from many places is one copy held from the
// same places). It never rejects a value.
//
// A container still being copied (on the Path) has no entry, so a cycle is
// met by Path.Enter as before. The copy of a container found below a cycle
// ancestor may end at that ancestor (kept as the caller's own value); a later
// visit from outside the cycle then gets the same copy rather than a fresh
// one: the values a cycle ends are reported where the copy is written out.
//
// The memo starts after copiesAfter visits, so the copy of an ordinary value
// (a few thousand containers) allocates nothing for it, and a value that
// shares containers through many paths costs at most copiesAfter extra steps
// before the work is linear.
//
// The originals must stay reachable while the walk runs (they are the
// caller's values, so they do); Copies keys on their addresses.
type Copies struct {
	m      map[Ref]any
	pairs  map[[2]Ref]any
	visits int
}

const copiesAfter = 1 << 16

func (c *Copies) active() bool {
	if t := copiesAfterTest.Load(); t != 0 {
		return c.visits > int(t-1)
	}
	return c.visits > copiesAfter
}

// Copies is the memo that belongs to this path, as Done is.
func (p *Path) Copies() *Copies { return &p.copies }

// CopyOf returns the copy recorded for the container v. It counts the visit
// and does nothing else (v is not boxed) until the memo is on.
func CopyOf[T any](c *Copies, v T) (T, bool) {
	var zero T
	if c.visits++; !c.active() {
		return zero, false
	}
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return zero, false
	}
	got, ok := c.m[ref]
	if !ok {
		return zero, false
	}
	return got.(T), true
}

// RecordCopy records out as the copy of the container v (when the memo is on).
func RecordCopy[T any](c *Copies, v, out T) {
	if !c.active() {
		return
	}
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return
	}
	if c.m == nil {
		c.m = map[Ref]any{}
	}
	c.m[ref] = out
}

// PairOf is CopyOf for a merge: the result of merging the container b into
// the container a.
func PairOf[T any](c *Copies, a, b T) (T, bool) {
	var zero T
	if c.visits++; !c.active() {
		return zero, false
	}
	ra, ok1 := refOf(reflect.ValueOf(a))
	rb, ok2 := refOf(reflect.ValueOf(b))
	if !ok1 || !ok2 {
		return zero, false
	}
	got, ok := c.pairs[[2]Ref{ra, rb}]
	if !ok {
		return zero, false
	}
	return got.(T), true
}

// RecordPair records out as the result of merging b into a (when the memo is on).
func RecordPair[T any](c *Copies, a, b, out T) {
	if !c.active() {
		return
	}
	ra, ok1 := refOf(reflect.ValueOf(a))
	rb, ok2 := refOf(reflect.ValueOf(b))
	if !ok1 || !ok2 {
		return
	}
	if c.pairs == nil {
		c.pairs = map[[2]Ref]any{}
	}
	c.pairs[[2]Ref{ra, rb}] = out
}

// Len is the number of copies recorded.
func (c *Copies) Len() int { return len(c.m) }

// copiesAfterTest is the test hook of copiesAfter: 0 is production, n+1 means
// the memo starts after n visits (SetCopiesAfterForTest).
var copiesAfterTest atomic.Int64

// SetCopiesAfterForTest makes every Copies start its memo after n visits (n >=
// 0; 0: from the first container) instead of 65,536, so that a model of the
// clones can enumerate small values; it returns the function that restores the
// production value. Production code never calls it. Tests that install it must
// not run in parallel with other tests of their package.
func SetCopiesAfterForTest(n int) (restore func()) {
	if n < 0 {
		n = 0
	}
	prev := copiesAfterTest.Swap(int64(n) + 1)
	return func() { copiesAfterTest.Store(prev) }
}
