package googlevertex

import "reflect"

// isNilOption reports whether a provider option value is absent for TS
// (undefined): nil, a typed nil pointer such as (*VertexEmbeddingProviderOptions)(nil),
// or a nil map or slice. Such a value is treated like a missing key.
func isNilOption(v interface{}) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
