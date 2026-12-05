package providers_test

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR110provToolOutputSchemaNoneEqualsNil: a tool's OutputSchema holding no
// schema (typed nil or zero wrapper) builds the same request as a nil one, in
// every language-model key and both methods (round 109 covered Parameters and
// ResponseFormat.Schema only).
func TestR110provToolOutputSchemaNoneEqualsNil(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every provider")
	}
	forms := r109provTypedNilForms()
	var names []string
	for n := range forms {
		names = append(names, n)
	}
	sort.Strings(names)
	mk := func(s interface{}) *provider.GenerateOptions {
		o := r108provBase()
		o.Tools = []types.Tool{{Name: "t", Description: "d",
			Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			OutputSchema: s}}
		return o
	}
	for _, key := range r108provAllKeys() {
		key := key
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"generate", "stream"} {
				want, err := r109provBodies(key, method, func() *provider.GenerateOptions { return mk(nil) })
				if err != nil {
					t.Skip(err)
				}
				for _, n := range names {
					got, err := r109provBodies(key, method, func() *provider.GenerateOptions { return mk(forms[n]) })
					if err != nil {
						t.Fatalf("%s OutputSchema %s: %v", method, n, err)
					}
					if strings.Join(got, "\n") != strings.Join(want, "\n") {
						t.Errorf("%s OutputSchema %s: body differs from nil\n got: %.300s\nwant: %.300s", method, n, strings.Join(got, "|"), strings.Join(want, "|"))
					}
				}
			}
		})
	}
}

// TestR110provErrorTextOrdinaryValuesEqualPercentV: the option errors that
// round 109 moved from %v to cycleguard.Sprint name an ordinary rejected value
// exactly as %v printed it at d4aff43a1 (error text is caller-visible).
func TestR110provErrorTextOrdinaryValuesEqualPercentV(t *testing.T) {
	vals := []interface{}{"bogus", 42, 1.5, true, []interface{}{"a", 1}, map[string]interface{}{"k": "v"}, []string{"x"}}
	var n int64
	srv := r108provServer(&n, nil)
	defer srv.Close()
	for _, c := range r109provCases() {
		// Only perplexity puts the value in the returned text (bedrock wraps
		// it in a fixed message); tool-result fallbacks run after a JSON
		// encode failure only, never for ordinary values.
		if c.key != "perplexity" {
			continue
		}
		for _, v := range vals {
			lm, err := r108provModel(c.key, srv.URL)
			if err != nil || lm == nil {
				t.Skipf("no model %s: %v", c.key, err)
			}
			gerr := r108provRun(lm, "generate", c.opts(v))
			if gerr == nil {
				continue // a value this option accepts (the string / number forms of some options)
			}
			want := fmt.Sprintf("%v", v)
			if !strings.Contains(gerr.Error(), want) {
				// Options that reject the type before printing it name nothing.
				if strings.Contains(gerr.Error(), "invalid") || strings.Contains(gerr.Error(), "expected") {
					t.Errorf("%s/%s with %#v: error %.200q does not contain %%v text %q", c.key, c.name, v, gerr.Error(), want)
				}
			}
		}
	}
}

// r110provNullSchemaMember reports the first tool-schema member that is JSON
// null in a request body (parameters / input_schema / inputSchema /
// parametersJsonSchema / json), or "".
func r110provNullSchemaMember(v interface{}) string {
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			switch k {
			case "parameters", "input_schema", "inputSchema", "parametersJsonSchema":
				if e == nil {
					return k
				}
			}
			if r := r110provNullSchemaMember(e); r != "" {
				return r
			}
		}
	case []interface{}:
		for _, e := range x {
			if r := r110provNullSchemaMember(e); r != "" {
				return r
			}
		}
	}
	return ""
}

// TestR110provNilToolParametersNeverNull: for every language-model key, a tool
// with nil Parameters sends no JSON null as its schema member (generate and
// stream), and each typed nil / zero schema form still builds the nil body.
func TestR110provNilToolParametersNeverNull(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every provider")
	}
	mk := func(s interface{}) *provider.GenerateOptions {
		o := r108provBase()
		o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: s}}
		return o
	}
	forms := r109provTypedNilForms()
	for _, key := range r108provAllKeys() {
		key := key
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"generate", "stream"} {
				want, err := r109provBodies(key, method, func() *provider.GenerateOptions { return mk(nil) })
				if err != nil {
					t.Skip(err)
				}
				for _, b := range want {
					var v interface{}
					if json.Unmarshal([]byte(b), &v) == nil {
						if m := r110provNullSchemaMember(v); m != "" {
							t.Errorf("%s: nil Parameters sent null %q: %.300s", method, m, b)
						}
					}
				}
				for n, f := range forms {
					got, err := r109provBodies(key, method, func() *provider.GenerateOptions { return mk(f) })
					if err != nil {
						t.Fatalf("%s: form %s: %v", method, n, err)
					}
					if strings.Join(got, "\n") != strings.Join(want, "\n") {
						t.Errorf("%s: form %s differs from nil", method, n)
					}
				}
			}
		})
	}
}
