package elevenlabs

import (
	"fmt"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// normalizeProviderOptions returns providerOptions with Go-typed literals
// (map[string]bool, map[string]float64, []map[string]interface{}, int64 and
// the other integer kinds) read through their JSON form
// (providerutils.NormalizeOptionsJSON), the shape TS parseProviderOptions
// sees and the map-based readers expect. Values holding the package's typed
// option structs (SpeechModelOptions, SpeechVoiceSettings,
// []PronunciationDictionaryLocator, ...) are kept as they are: the readers
// accept them directly, and the speech structs have no JSON tags. The input
// is not modified.
//
// Provider options are the caller's own values: one that contains itself is
// left as it is (its encoding reports the cycle) instead of being walked
// until the stack overflows. One nested more than 10,000 levels deep is an
// error saying so: it is not a cycle, and the walk below stops at that depth,
// so the options would otherwise be read without being normalized.
func normalizeProviderOptionsErr(providerOptions map[string]interface{}) (map[string]interface{}, error) {
	if providerOptions == nil {
		return nil, nil
	}
	if err := cycleguard.Check(providerOptions); err != nil {
		if errwalk.Is(err, cycleguard.ErrTooDeep) {
			return nil, providererrors.NewArgumentError("providerOptions", fmt.Sprintf("providerOptions is nested more than %d levels deep and cannot be read", cycleguard.MaxDepth), err)
		}
		return providerOptions, nil
	}
	out, _ := normalizeOptionValue(providerOptions).(map[string]interface{})
	if out == nil {
		return providerOptions, nil
	}
	return out, nil
}

func normalizeOptionValue(v interface{}) interface{} {
	if !holdsStruct(reflect.ValueOf(v)) {
		return providerutils.NormalizeOptionsJSON(map[string]interface{}{"v": v})["v"]
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = normalizeOptionValue(iter.Value().Interface())
		}
		return out
	}
	// A struct, a pointer to one, or a typed struct slice: kept.
	return v
}

// holdsStruct reports whether v is or contains a struct (other than through
// an interface holding only JSON-shaped values).
func holdsStruct(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Struct:
		return true
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil() && holdsStruct(rv.Elem())
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if holdsStruct(iter.Value()) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if k := rv.Type().Elem().Kind(); k == reflect.Struct || (k == reflect.Pointer && rv.Type().Elem().Elem().Kind() == reflect.Struct) {
			return true
		}
		for i := 0; i < rv.Len(); i++ {
			if holdsStruct(rv.Index(i)) {
				return true
			}
		}
	}
	return false
}

// normalizeProviderOptions is normalizeProviderOptionsErr for a caller that
// cannot fail: options nested too deeply are returned as they are.
func normalizeProviderOptions(providerOptions map[string]interface{}) map[string]interface{} {
	out, err := normalizeProviderOptionsErr(providerOptions)
	if err != nil {
		return providerOptions
	}
	return out
}
