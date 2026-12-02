package acp

import "reflect"

// maxSettingsCloneDepth bounds the recursion of the copy: below it a value is
// shared, not copied (a stack overflow is fatal). DoStart rejects a value that
// deep through rejectCyclicSettings (the depth cap named in its error), so the
// shared part is never sent.
const maxSettingsCloneDepth = 10000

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
// the longest window reached are not read, and every copied window has its
// length as its capacity, so the copy exposes nothing the caller's windows
// could not reach and an append to one window never writes into another. Functions, channels and unexported fields are shared (they cannot
// be changed through the caller's value).
func cloneSettingsValue[T any](v T) (T, error) {
	c := &settingsCloner{seen: map[settingsKey]reflect.Value{}, slices: map[settingsKey]*clonedBacking{}}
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

// clonedBacking is the copy of one caller backing array: out has the
// caller's capacity, and elements [0, n) have been copied (or are being
// copied: n is raised before an element is walked, so a window nested inside
// that element returns the shared backing and ends on a cycle).
type clonedBacking struct {
	out reflect.Value
	n   int
}

type settingsCloner struct {
	seen   map[settingsKey]reflect.Value
	slices map[settingsKey]*clonedBacking
}

func (c *settingsCloner) clone(v reflect.Value, depth int) (reflect.Value, error) {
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
			b = &clonedBacking{out: reflect.MakeSlice(v.Type(), v.Cap(), v.Cap())}
			c.slices[key] = b
		}
		if v.Cap() > b.out.Len() {
			// A window with a larger capacity than the first one seen
			// (a[:2:2], then a[:5]): grow the copy. Windows returned before
			// keep the old copy, whose elements are the same copied values;
			// only a window nested inside an element still being copied
			// misses that element there, and such a window contains the
			// element itself (a cycle, rejected by rejectCyclicSettings).
			grown := reflect.MakeSlice(v.Type(), v.Cap(), v.Cap())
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
			e, err := c.clone(v.Index(i), depth+1)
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
		e, err := c.clone(v.Elem(), depth+1)
		if err != nil {
			return reflect.Value{}, err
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
			e, err := c.clone(v.Field(i), depth+1)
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
	deep(func() (err error) { settings.PortEndpoint, err = cloneSettingsValue(settings.PortEndpoint); return })
	return cloneErr
}
