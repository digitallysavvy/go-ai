package deepseek

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsbBody(t *testing.T, po map[string]interface{}) (map[string]interface{}, []types.Warning, error) {
	t.Helper()
	m := NewLanguageModel(New(Config{APIKey: "k"}), "deepseek-chat")
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
	body, w, err := m.buildRequestBodyWithWarnings(opts, false)
	return body, w, err
}

// A typed nil pointer, a nil map and a nil slice behave like an absent option
// namespace (TS undefined): same request body, same warnings, no error.
func TestR102clsbTypedNilOptionsAreAbsent(t *testing.T) {
	want, wantW, wantErr := r102clsbBody(t, nil)
	for i, v := range []interface{}{
		map[string]interface{}(nil), map[string]string(nil), (*map[string]interface{})(nil),
		(*types.Prompt)(nil), (*struct{ X int })(nil),
	} {
		got, gotW, gotErr := r102clsbBody(t, map[string]interface{}{"deepseek": v})
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotW, wantW) || (gotErr == nil) != (wantErr == nil) {
			t.Errorf("%d (%T): body %v, warnings %v, err %v; want %v, %v, %v", i, v, got, gotW, gotErr, want, wantW, wantErr)
		}
	}
}

// zod matches option keys exactly: a wrongly cased key is not an option.
func TestR102clsbOptionKeysAreExact(t *testing.T) {
	want, _, _ := r102clsbBody(t, nil)
	got, _, err := r102clsbBody(t, map[string]interface{}{"deepseek": map[string]interface{}{"User": "u", "USER": "u", "Thinking": map[string]interface{}{"type": "enabled"}, "Seed": 1, "TEMPERATURE": 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"user", "thinking", "seed", "temperature"} {
		if _, has := got[k]; has {
			if _, wantHas := want[k]; !wantHas {
				t.Errorf("wrongly-cased option applied as %q: %v", k, got)
			}
		}
	}
}
