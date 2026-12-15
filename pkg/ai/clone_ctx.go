package ai

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// cloneCtx is the state of one deep copy of a caller's value: the path of
// containers being copied (cycle and depth guard), and the copy of each
// container whose copy is still being filled. A container that contains itself
// is met again while its copy is filled; it is then replaced by that copy, so
// the copy contains itself and never points back into the caller's value (TS
// structuredClone and cloneModelMessages keep the cycle inside the copy).
type cloneCtx struct {
	*cycleguard.Path
	// building maps a container of the source to its copy under construction.
	building map[cycleguard.Ref]any
	// structs, when set, copies a struct value or a non-nil pointer to a struct
	// met inside a map or slice (the message walk of CloneModelMessages); nil
	// keeps such values as they are.
	structs func(v reflect.Value, c *cloneCtx) reflect.Value
	// shared, when keepSharing is set, maps each finished container of the
	// source to its copy, so a container held from two places (two byte slices
	// of one backing array, a map used twice) is one copy held from the same
	// two places: equal and aliased inside the copy, independent of the source.
	keepSharing bool
	shared      map[cycleguard.Ref]any
}

// sharedCopy returns the copy already made of the container v.
func (c *cloneCtx) sharedCopy(v any) (any, bool) {
	if !c.keepSharing || len(c.shared) == 0 {
		return nil, false
	}
	ref, ok := cycleguard.RefOf(v)
	if !ok {
		return nil, false
	}
	out, ok := c.shared[ref]
	return out, ok
}

// recordShared remembers out as the copy of the container v.
func (c *cloneCtx) recordShared(v, out any) {
	if !c.keepSharing {
		return
	}
	ref, ok := cycleguard.RefOf(v)
	if !ok {
		return
	}
	if c.shared == nil {
		c.shared = map[cycleguard.Ref]any{}
	}
	c.shared[ref] = out
}

func newCloneCtx() *cloneCtx { return &cloneCtx{Path: cycleguard.New()} }

// pending returns the copy under construction of the container v, when v is
// one the walk is inside of.
func (c *cloneCtx) pending(v any) (any, bool) {
	if len(c.building) == 0 {
		return nil, false
	}
	ref, ok := cycleguard.RefOf(v)
	if !ok {
		return nil, false
	}
	out, ok := c.building[ref]
	return out, ok
}

// begin records out as the copy of the source container in, until the returned
// function is called (when the copy is filled).
func (c *cloneCtx) begin(in, out any) (end func()) {
	ref, ok := cycleguard.RefOf(in)
	if !ok {
		return func() {}
	}
	if c.building == nil {
		c.building = map[cycleguard.Ref]any{}
	}
	c.building[ref] = out
	return func() { delete(c.building, ref) }
}

// pendingCopy is pending for a typed container: the copy under construction
// of v, as a value of v's own type.
func pendingCopy[T any](c *cloneCtx, v T) (T, bool) {
	own, ok := c.pending(v)
	if !ok {
		var zero T
		return zero, false
	}
	t, ok := own.(T)
	return t, ok
}
