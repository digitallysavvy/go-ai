package ai

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
)

// cloneCtx is the state of one deep copy of a caller's value: the path of
// containers being copied (cycle and depth guard), and the copy of each
// container whose copy is still being filled. A container that contains itself
// is met again while its copy is filled; it is then replaced by that copy, so
// the copy contains itself and never points back into the caller's value (TS
// structuredClone and cloneModelMessages keep the cycle inside the copy).
//
// The copies being filled are a stack that follows the walk (push after the
// copy is made, pop when it is filled), searched only when a container is met
// again: the copy of a value without a cycle allocates nothing for it beyond
// the stack itself, whose first entries are in the context. The context holds
// no pointer to itself and is passed to no function value, so a copy whose
// context does not outlive it keeps the context on the stack.
type cloneCtx struct {
	cycleguard.Path
	// inline and more hold the containers of the source whose copy is being
	// filled, innermost last, with that copy: the first len(inline) in inline,
	// the rest in more.
	inline [4]buildingCopy
	n      int
	more   []buildingCopy
	// messages, when set, copies a struct value or a non-nil pointer to a
	// struct met inside a map or slice with cloneModelValue (the message walk
	// of CloneModelMessages); unset keeps such values as they are.
	messages bool
	// shared, when keepSharing is set, maps each finished container of the
	// source to its copy, so a container held from two places (two byte slices
	// of one backing array, a map used twice) is one copy held from the same
	// two places: equal and aliased inside the copy, independent of the source.
	keepSharing bool
	shared      map[cycleguard.Ref]any
}

// buildingCopy is one container of the source whose copy is being filled.
type buildingCopy struct {
	ref cycleguard.Ref
	out any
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

// newCloneCtx returns the context of one copy.
func newCloneCtx() *cloneCtx { return &cloneCtx{} }

// pending returns the copy under construction of the container v, when v is
// one the walk is inside of.
func (c *cloneCtx) pending(v any) (any, bool) {
	if c.n == 0 {
		return nil, false
	}
	ref, ok := cycleguard.RefOf(v)
	if !ok {
		return nil, false
	}
	for i := c.n - 1; i >= 0; i-- {
		if e := c.entry(i); e.ref == ref {
			return e.out, true
		}
	}
	return nil, false
}

// entry is the i-th container whose copy is being filled (0 is the outermost).
func (c *cloneCtx) entry(i int) *buildingCopy {
	if i < len(c.inline) {
		return &c.inline[i]
	}
	return &c.more[i-len(c.inline)]
}

// push records out as the copy of the source container whose identity is ref
// (the Ref its Enter returned) until the matching pop, when the copy is
// filled. A zero ref (an empty container) is pushed as well, so every push has
// its pop; it never matches a lookup.
func (c *cloneCtx) push(ref cycleguard.Ref, out any) {
	if c.n < len(c.inline) {
		c.inline[c.n] = buildingCopy{ref: ref, out: out}
	} else {
		c.more = append(c.more, buildingCopy{ref: ref, out: out})
	}
	c.n++
}

// pop ends the innermost push.
func (c *cloneCtx) pop() {
	c.n--
	if c.n < len(c.inline) {
		c.inline[c.n] = buildingCopy{}
		return
	}
	c.more[len(c.more)-1] = buildingCopy{}
	c.more = c.more[:len(c.more)-1]
}

// begin is push for a container the walk did not Enter (the message walk of
// CloneModelMessages): its identity is taken from in. The caller pops.
func (c *cloneCtx) begin(in, out any) {
	ref, _ := cycleguard.RefOf(in)
	c.push(ref, out)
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

// cycleCopy is the copy under construction of v when Enter refused v because
// it is already on the path (err is cycleguard.ErrCycle): a container met
// again inside itself. Only a container on the path can be being filled, so
// the walk asks only then.
func cycleCopy[T any](c *cloneCtx, v T, err error) (T, bool) {
	if !errwalk.Is(err, cycleguard.ErrCycle) {
		var zero T
		return zero, false
	}
	return pendingCopy(c, v)
}
