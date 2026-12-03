package cycleguard

import "reflect"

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
// The originals must stay reachable while the walk runs (they are the
// caller's values, so they do); Copies keys on their addresses.
type Copies struct {
	m     map[Ref]any
	pairs map[[2]Ref]any
}

// Copies is the memo that belongs to this path, as Done is.
func (p *Path) Copies() *Copies {
	if p.copies == nil {
		p.copies = &Copies{}
	}
	return p.copies
}

// Get returns the copy recorded for v.
func (c *Copies) Get(v interface{}) (copy interface{}, ok bool) {
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return nil, false
	}
	copy, ok = c.m[ref]
	return copy, ok
}

// Put records out as the copy of v.
func (c *Copies) Put(v, out interface{}) {
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return
	}
	if c.m == nil {
		c.m = map[Ref]any{}
	}
	c.m[ref] = out
}

// Len is the number of copies recorded.
func (c *Copies) Len() int { return len(c.m) }

// GetPair and PutPair are Get and Put for a merge: the result of merging the
// container b into the container a (both non-empty maps or slices).
func (c *Copies) GetPair(a, b interface{}) (merged interface{}, ok bool) {
	ra, ok1 := refOf(reflect.ValueOf(a))
	rb, ok2 := refOf(reflect.ValueOf(b))
	if !ok1 || !ok2 {
		return nil, false
	}
	merged, ok = c.pairs[[2]Ref{ra, rb}]
	return merged, ok
}

// PutPair records out as the result of merging b into a.
func (c *Copies) PutPair(a, b, out interface{}) {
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
