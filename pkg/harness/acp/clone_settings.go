package acp

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// maxSettingsCloneDepth bounds the recursion of the copy in nested containers
// (maps, slices, pointers; interfaces, structs and arrays add no level): below
// it a value is shared, not copied (a stack overflow is fatal). DoStart rejects
// a value that deep through rejectCyclicSettings (the depth cap named in its
// error, cycleguard.MaxDepth containers, counted from the setting's own root,
// so a few levels less than here), so the shared part is never sent.
const maxSettingsCloneDepth = cycleguard.MaxDepth + 16

// cloneSettingsValue is a deep copy of a caller-owned settings value (the
// map[string]any / []any trees of MCPServers, ClientCapabilities, SessionMeta,
// Authentication.Meta, ProviderAuthentication.GatewayEnv, a permission target's
// Value). Maps, slices, arrays, pointers, interfaces and the exported fields of
// structs are copied; an identity reached twice (a shared or cyclic container)
// is copied once, so the walk is linear in the distinct containers and ends on
// a cycle. Slices that share a backing array from the same first element (the
// prefix windows a[:1], a[:2], ... of one array) share one copied backing
// array too: each element is copied once, and the budget of
// rejectCyclicSettings still sees the windows as one container. Elements past
// the longest window reached are neither read nor allocated (a window costs
// its length, not the capacity of the caller's array), and every copied
// window has its length as its capacity, so the copy exposes nothing the caller's windows
// could not reach and an append to one window never writes into another. Functions, channels and unexported fields are shared (they cannot
// be changed through the caller's value).
func cloneSettingsValue[T any](v T) (T, error) {
	// Pass 1 finds the longest window of every backing array; pass 2 allocates
	// each copied backing array at that length at once, so the windows
	// a[:1]..a[:n] of one array share ONE copy (they alias each other as the
	// caller's do) and a window costs its length, not the caller's capacity.
	first := &settingsCloner{steps: cycleguard.NewStepCounter(), seen: map[settingsKey]reflect.Value{}, slices: map[settingsKey]*clonedBacking{}, longest: map[settingsKey]int{}}
	if _, err := first.clone(reflect.ValueOf(&v).Elem(), 0); err != nil {
		var zero T
		return zero, err
	}
	c := &settingsCloner{steps: cycleguard.NewStepCounter(), seen: map[settingsKey]reflect.Value{}, slices: map[settingsKey]*clonedBacking{}, longest: first.longest, sized: true}
	out, err := c.clone(reflect.ValueOf(&v).Elem(), 0)
	if err != nil {
		var zero T
		return zero, err
	}
	return out.Interface().(T), nil
}

type settingsKey struct {
	ptr uintptr
	typ reflect.Type
}

// clonedBacking is the copy of one caller backing array from the first
// element of a window: out is as long as the longest window seen (at most the
// caller's capacity), and elements [0, n) have been copied (or are being
// copied: n is raised before an element is walked, so a window nested inside
// that element returns the shared backing and ends on a cycle).
type clonedBacking struct {
	out reflect.Value
	n   int
}

type settingsCloner struct {
	seen   map[settingsKey]reflect.Value
	slices map[settingsKey]*clonedBacking
	// longest is the longest window seen of each backing array (filled by
	// pass 1); sized is set in pass 2, which allocates that length up front.
	longest map[settingsKey]int
	sized   bool
	// boxes memoizes the copy of a struct or array value held by an interface
	// by the identity of its box (cycleguard.BoxIdentity): a value that holds
	// one box from many places is copied once, as for a shared pointer.
	boxes   map[cycleguard.Ref]reflect.Value
	boxKeep []any // the boxes of the identities above stay alive with the copy
	steps   cycleguard.StepCounter
}

// clone never returns a non-nil error today: every error branch of clone and
// cloneSettingsValue is unreachable (found by mutation, round 116). The result
// is kept as the extension point for a budget on the copy; the CreateACP caller
// checks the budget first (rejectCyclicSettings), as the standing ruling says
// a copy with no error path gets none of its own.
func (c *settingsCloner) clone(v reflect.Value, depth int) (reflect.Value, error) {
	c.steps.Step() // counts under a test bound only
	if depth > maxSettingsCloneDepth {
		return v, nil
	}
	switch v.Kind() {
	case reflect.Map:
		if v.IsNil() {
			return v, nil
		}
		key := settingsKey{v.Pointer(), v.Type()}
		if done, ok := c.seen[key]; ok {
			return done, nil
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		c.seen[key] = out
		iter := v.MapRange()
		for iter.Next() {
			k, err := c.clone(iter.Key(), depth+1)
			if err != nil {
				return reflect.Value{}, err
			}
			e, err := c.clone(iter.Value(), depth+1)
			if err != nil {
				return reflect.Value{}, err
			}
			out.SetMapIndex(k, e)
		}
		return out, nil
	case reflect.Slice:
		if v.IsNil() {
			return v, nil
		}
		key := settingsKey{v.Pointer(), v.Type()}
		b, ok := c.slices[key]
		if !ok {
			n := v.Len()
			if c.sized {
				n = c.longest[key]
			}
			b = &clonedBacking{out: reflect.MakeSlice(v.Type(), n, n)}
			c.slices[key] = b
		}
		if !c.sized && v.Len() > c.longest[key] {
			c.longest[key] = v.Len()
		}
		if v.Len() > b.out.Len() {
			// A longer window than the first one seen (a[:2], then a[:5]):
			// grow the copy by doubling (pass 1 of the copy only; pass 2 never grows),
			// so the copy is linear in the windows' lengths (chunks
			// data[i:i+k] of one array have a capacity that runs to its end;
			// allocating that for each chunk is quadratic). Windows returned
			// before keep the old copy, whose elements are the same copied
			// values; only a window nested inside an element still being
			// copied misses that element there, and such a window contains
			// the element itself (a cycle, rejected by rejectCyclicSettings).
			size := max(v.Len(), 2*b.out.Len())
			grown := reflect.MakeSlice(v.Type(), size, size)
			reflect.Copy(grown, b.out)
			b.out = grown
		}
		for b.n < v.Len() {
			i := b.n
			b.n++
			e, err := c.clone(v.Index(i), depth+1)
			if err != nil {
				return reflect.Value{}, err
			}
			b.out.Index(i).Set(e)
		}
		return b.out.Slice3(0, v.Len(), v.Len()), nil
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			e, err := c.clone(v.Index(i), depth)
			if err != nil {
				return reflect.Value{}, err
			}
			out.Index(i).Set(e)
		}
		return out, nil
	case reflect.Pointer:
		if v.IsNil() {
			return v, nil
		}
		key := settingsKey{v.Pointer(), v.Type()}
		if done, ok := c.seen[key]; ok {
			return done, nil
		}
		out := reflect.New(v.Type().Elem())
		c.seen[key] = out
		e, err := c.clone(v.Elem(), depth+1)
		if err != nil {
			return reflect.Value{}, err
		}
		out.Elem().Set(e)
		return out, nil
	case reflect.Interface:
		if v.IsNil() {
			return v, nil
		}
		// A struct or array value is held in a box the interface words share:
		// the copy of it is made once per box (the memo holds the copied value;
		// every interface that held the box gets its own shallow copy of it,
		// which points at the same copied parts).
		boxRef, boxKeep, isBox := cycleguard.BoxIdentity(v)
		var e reflect.Value
		if isBox {
			e = c.boxes[boxRef]
		}
		if !e.IsValid() {
			var err error
			if e, err = c.clone(v.Elem(), depth); err != nil {
				return reflect.Value{}, err
			}
			if isBox {
				if c.boxes == nil {
					c.boxes = map[cycleguard.Ref]reflect.Value{}
				}
				c.boxes[boxRef] = e
				c.boxKeep = append(c.boxKeep, boxKeep)
			}
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(e)
		return out, nil
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		out.Set(v) // unexported fields are shared
		for i := 0; i < v.NumField(); i++ {
			if !v.Type().Field(i).IsExported() {
				continue
			}
			e, err := c.clone(v.Field(i), depth)
			if err != nil {
				return reflect.Value{}, err
			}
			out.Field(i).Set(e)
		}
		return out, nil
	}
	return v, nil
}

// cloneCallerSettings replaces the nested containers of settings that the
// caller still owns with deep copies.
func cloneCallerSettings(settings *Settings) error {
	var cloneErr error
	deep := func(clone func() error) {
		if cloneErr == nil {
			cloneErr = clone()
		}
	}
	deep(func() (err error) { settings.MCPServers, err = cloneSettingsValue(settings.MCPServers); return })
	deep(func() (err error) {
		settings.ClientCapabilities, err = cloneSettingsValue(settings.ClientCapabilities)
		return
	})
	deep(func() (err error) { settings.SessionMeta, err = cloneSettingsValue(settings.SessionMeta); return })
	deep(func() (err error) { settings.Authentication, err = cloneSettingsValue(settings.Authentication); return })
	deep(func() (err error) {
		settings.ProviderAuthentication, err = cloneSettingsValue(settings.ProviderAuthentication)
		return
	})
	deep(func() (err error) {
		settings.PermissionModeMapping, err = cloneSettingsValue(settings.PermissionModeMapping)
		return
	})
	deep(func() (err error) { settings.Auth, err = cloneSettingsValue(settings.Auth); return })
	// the input schemas of the builtin tools are sent in the turn start configuration
	deep(func() (err error) { settings.BuiltinTools, err = cloneSettingsValue(settings.BuiltinTools); return })
	deep(func() (err error) { settings.PortEndpoint, err = cloneSettingsValue(settings.PortEndpoint); return })
	return cloneErr
}
