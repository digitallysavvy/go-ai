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
	out, _ := gatewayPruneAbsent(providerOptions)
	return out.(map[string]interface{})
}

// gatewayPruneAbsent returns v without absent members (see
// gatewayWireProviderOptions) and whether anything was removed.
func gatewayPruneAbsent(v interface{}) (interface{}, bool) {
	switch c := v.(type) {
	case map[string]interface{}:
		var out map[string]interface{}
		for k, member := range c {
			if isNilProviderOption(member) {
				if out == nil {
					out = copyGatewayMembers(c)
				}
				delete(out, k)
				continue
			}
			if pruned, changed := gatewayPruneAbsent(member); changed {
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
		var out []interface{}
		for i, element := range c {
			// A nil element of a list is kept (a JS null); only containers
			// inside it are cleaned.
			if pruned, changed := gatewayPruneAbsent(element); changed {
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
