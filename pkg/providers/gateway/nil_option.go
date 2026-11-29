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
// member). The caller's map is not modified; it is returned as is when no
// member is absent.
func gatewayWireProviderOptions(providerOptions map[string]interface{}) map[string]interface{} {
	hasAbsent := false
	for _, v := range providerOptions {
		if isNilProviderOption(v) {
			hasAbsent = true
			break
		}
	}
	if !hasAbsent {
		return providerOptions
	}
	out := make(map[string]interface{}, len(providerOptions))
	for k, v := range providerOptions {
		if !isNilProviderOption(v) {
			out[k] = v
		}
	}
	return out
}
