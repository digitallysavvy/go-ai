package azure

import "reflect"

// isNilOption reports whether a provider option value is absent: an untyped
// nil, or a typed nil pointer, map, slice or interface (for example
// (*AzureImageModelOptions)(nil)). TS reads undefined / null there, which
// parseProviderOptions treats as no options.
func isNilOption(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
