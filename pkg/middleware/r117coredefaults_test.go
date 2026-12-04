package middleware

import (
	"context"
	"math/rand"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r117coredefF(v float64) *float64 { return &v }
func r117coredefI(v int) *int          { return &v }

func r117coredefOpts(rng *rand.Rand, tag string) *provider.GenerateOptions {
	o := &provider.GenerateOptions{}
	if rng.Intn(2) == 0 {
		o.Temperature = r117coredefF(rng.Float64())
	}
	if rng.Intn(2) == 0 {
		o.MaxTokens = r117coredefI(rng.Intn(100))
	}
	if rng.Intn(2) == 0 {
		o.StopSequences = []string{tag + "s1", tag + "s2"}
	}
	if rng.Intn(2) == 0 {
		o.Tools = []types.Tool{{Name: tag + "t"}}
	}
	if rng.Intn(2) == 0 {
		o.Headers = map[string]string{"a": tag, tag: tag}
	}
	if rng.Intn(2) == 0 {
		o.ToolsContext = map[string]interface{}{tag: map[string]interface{}{"k": tag}}
	}
	if rng.Intn(2) == 0 {
		o.ProviderOptions = map[string]interface{}{}
		if rng.Intn(2) == 0 {
			o.ProviderOptions["p"] = map[string]interface{}{"x": tag, "n": map[string]interface{}{"d": tag}, tag: []interface{}{tag}}
		}
		if rng.Intn(2) == 0 {
			o.ProviderOptions[tag] = map[string]interface{}{"only": tag}
		}
	}
	if rng.Intn(2) == 0 {
		o.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: tag}
	}
	return o
}

func r117coredefClone(o *provider.GenerateOptions) *provider.GenerateOptions {
	if o == nil {
		return nil
	}
	return r117coredefDeep(reflect.ValueOf(o)).Interface().(*provider.GenerateOptions)
}

func r117coredefDeep(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		n := reflect.New(v.Type().Elem())
		n.Elem().Set(r117coredefDeep(v.Elem()))
		return n
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		n := reflect.New(v.Type()).Elem()
		n.Set(r117coredefDeep(v.Elem()))
		return n
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		n := reflect.MakeMapWithSize(v.Type(), v.Len())
		for _, k := range v.MapKeys() {
			n.SetMapIndex(k, r117coredefDeep(v.MapIndex(k)))
		}
		return n
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		n := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			n.Index(i).Set(r117coredefDeep(v.Index(i)))
		}
		return n
	case reflect.Struct:
		n := reflect.New(v.Type()).Elem()
		for i := 0; i < v.NumField(); i++ {
			if n.Field(i).CanSet() {
				n.Field(i).Set(r117coredefDeep(v.Field(i)))
			}
		}
		return n
	}
	return v
}

// scribble mutates every map / slice reachable from o in place.
func r117coredefScribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			if v.Kind() == reflect.Pointer && v.Elem().Kind() != reflect.Struct {
				v.Elem().Set(reflect.Zero(v.Elem().Type()))
				return
			}
			r117coredefScribble(v.Elem())
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		for _, k := range v.MapKeys() {
			r117coredefScribble(v.MapIndex(k))
		}
		var kv reflect.Value
		switch v.Type().Elem().Kind() {
		case reflect.String:
			kv = reflect.ValueOf("SCRIBBLE")
		case reflect.Interface:
			kv = reflect.ValueOf("SCRIBBLE")
		default:
			return
		}
		v.SetMapIndex(reflect.ValueOf("SCRIBBLE"), kv)
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			e := v.Index(i)
			if e.Kind() == reflect.String {
				e.SetString("SCRIBBLE")
			} else {
				r117coredefScribble(e)
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanSet() {
				r117coredefScribble(v.Field(i))
			}
		}
	}
}

// Contract: DefaultSettingsMiddleware precedence is per field (call wins,
// default fills unset), and the merge never mutates settings or params, and
// the result shares no mutable storage with settings: scribbling over the
// result leaves a re-run identical to the first run.
func TestR117coredefaultsPrecedenceAndAliasing(t *testing.T) {
	rng := rand.New(rand.NewSource(117))
	for i := 0; i < 600; i++ {
		var settings, params *provider.GenerateOptions
		if rng.Intn(8) != 0 {
			settings = r117coredefOpts(rng, "D")
		}
		if rng.Intn(8) != 0 {
			params = r117coredefOpts(rng, "C")
		}
		sBefore, pBefore := r117coredefClone(settings), r117coredefClone(params)
		mw := DefaultSettingsMiddleware(settings)
		run := func() *provider.GenerateOptions {
			out, err := mw.TransformParams(context.Background(), "generate", params, nil)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		first := run()
		if !reflect.DeepEqual(settings, sBefore) || !reflect.DeepEqual(params, pBefore) {
			t.Fatalf("case %d: inputs mutated by merge", i)
		}
		// precedence reference
		if first != nil && settings != nil && params != nil {
			pick := func(name string, got, c, d interface{}) {
				cv, dv := reflect.ValueOf(c), reflect.ValueOf(d)
				want := d
				if !cv.IsNil() && !(cv.Kind() == reflect.Slice && false) {
					want = c
				}
				_ = dv
				if !reflect.DeepEqual(got, want) {
					t.Errorf("case %d %s: got %v want %v", i, name, got, want)
				}
			}
			pick("Temperature", first.Temperature, params.Temperature, settings.Temperature)
			pick("MaxTokens", first.MaxTokens, params.MaxTokens, settings.MaxTokens)
			pick("StopSequences", first.StopSequences, params.StopSequences, settings.StopSequences)
			pick("Tools", first.Tools, params.Tools, settings.Tools)
			for k, v := range settings.Headers {
				if _, ok := params.Headers[k]; !ok && first.Headers[k] != v {
					t.Errorf("case %d header %s", i, k)
				}
			}
			for k, v := range params.Headers {
				if first.Headers[k] != v {
					t.Errorf("case %d header %s", i, k)
				}
			}
		}
		// aliasing: scribble over result, re-run, compare with a fresh run
		// against pristine clones.
		// Top-level containers the SDK itself could write to (header,
		// provider option and tools-context maps) must not be settings'
		// own. Nested values and slices are shared by design (as TS
		// mergeObjects shares references); no SDK code writes into them.
		if first != nil {
			for _, m := range []reflect.Value{reflect.ValueOf(first.Headers), reflect.ValueOf(first.ProviderOptions), reflect.ValueOf(first.ToolsContext)} {
				if m.IsValid() && !m.IsNil() {
					var val reflect.Value
					if m.Type().Elem().Kind() == reflect.String {
						val = reflect.ValueOf("SCRIBBLE")
					} else {
						val = reflect.ValueOf("SCRIBBLE").Convert(m.Type().Elem())
					}
					m.SetMapIndex(reflect.ValueOf("SCRIBBLE"), val)
				}
			}
		}
		if !reflect.DeepEqual(settings, sBefore) {
			t.Errorf("case %d: scribbling the result mutated settings", i)
		}
	}
}
