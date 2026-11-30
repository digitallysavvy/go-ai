package gateway

import "reflect"

// isNilProviderOption reports whether a provider option value is a typed nil
// pointer (such as (*GatewayProviderOptions)(nil)) or a nil map or slice. TS
// has no such value: it is `undefined`, and JSON.stringify leaves an
// undefined member out of the request.
func isNilProviderOption(v interface{}) bool {
	if v == nil {
		return false // an untyped nil is an explicit null, sent as null
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// gatewayWireProviderOptions returns providerOptions without the members that
// hold a typed nil pointer or a nil map or slice (absent, like a TS undefined
// member), at any depth of nested map[string]interface{} / []interface{}
// containers. The caller's maps are not modified; a container is returned as
// is when nothing in it is absent.
func gatewayWireProviderOptions(providerOptions map[string]interface{}) map[string]interface{} {
	if providerOptions == nil {
		return nil
	}
	p := gatewayPruner{active: map[gatewayPathKey]bool{}}
	out, changed := p.prune(providerOptions, 0)
	wire := out.(map[string]interface{})
	// Members that were all absent options leave nothing: the call carries no
	// providerOptions, like an omitted map. A caller's own empty map stays {}.
	if changed && len(wire) == 0 {
		return nil
	}
	return wire
}

// gatewayMaxPruneDepth bounds the walk; a deeper value is left as it is
// (json.Marshal then reports what it cannot encode).
const gatewayMaxPruneDepth = 10000

// gatewayPathKey identifies a map or slice on the current path of the walk
// (pointer, length and type: a shorter view of the same backing array is a
// different value, a real cycle repeats all three).
type gatewayPathKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

// gatewayPruner walks provider options. A self-referencing map or slice is
// left as it is (the request encoder reports the cycle as an error) instead of
// recursing until the stack overflows.
type gatewayPruner struct {
	active map[gatewayPathKey]bool
}

// enter marks rv (a non-empty map or slice) as on the current path; ok is
// false when it already is.
func (p *gatewayPruner) enter(rv reflect.Value) (key gatewayPathKey, ok bool) {
	if rv.Len() == 0 {
		return gatewayPathKey{}, true
	}
	key = gatewayPathKey{ptr: rv.Pointer(), len: rv.Len(), typ: rv.Type()}
	if p.active[key] {
		return gatewayPathKey{}, false
	}
	p.active[key] = true
	return key, true
}

func (p *gatewayPruner) leave(key gatewayPathKey) {
	if key.ptr != 0 {
		delete(p.active, key)
	}
}

// prune returns v without absent members (see
// gatewayWireProviderOptions) and whether anything was removed.
func (p *gatewayPruner) prune(v interface{}, depth int) (interface{}, bool) {
	if depth > gatewayMaxPruneDepth {
		return v, false
	}
	switch c := v.(type) {
	case map[string]interface{}:
		key, ok := p.enter(reflect.ValueOf(c))
		if !ok {
			return v, false
		}
		defer p.leave(key)
		var out map[string]interface{}
		for k, member := range c {
			if isNilProviderOption(member) {
				if out == nil {
					out = copyGatewayMembers(c)
				}
				delete(out, k)
				continue
			}
			if pruned, changed := p.prune(member, depth+1); changed {
				if out == nil {
					out = copyGatewayMembers(c)
				}
				out[k] = pruned
			}
		}
		if out == nil {
			return c, false
		}
		return out, true
	case []interface{}:
		key, ok := p.enter(reflect.ValueOf(c))
		if !ok {
			return v, false
		}
		defer p.leave(key)
		var out []interface{}
		for i, element := range c {
			// A nil element of a list is kept (a JS null); only containers
			// inside it are cleaned.
			if pruned, changed := p.prune(element, depth+1); changed {
				if out == nil {
					out = append([]interface{}(nil), c...)
				}
				out[i] = pruned
			}
		}
		if out == nil {
			return c, false
		}
		return out, true
	}
	return v, false
}

func copyGatewayMembers(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
