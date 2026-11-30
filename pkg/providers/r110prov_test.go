package providers_test

import (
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
					got, _ := r109provBodies(key, method, func() *provider.GenerateOptions { return mk(forms[n]) })
					if strings.Join(got, "\n") != strings.Join(want, "\n") {
						t.Errorf("%s OutputSchema %s: body differs from nil\n got: %.300s\nwant: %.300s", method, n, strings.Join(got, "|"), strings.Join(want, "|"))
					}
				}
			}
		})
	}
}
