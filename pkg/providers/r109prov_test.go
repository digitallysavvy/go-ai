package providers_test

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r109provTypedNilForms are the typed nil schema values a caller can put on
// ResponseFormat.Schema or on a tool's Parameters. Each is no schema: the
// request body must equal the body sent with the field left nil.
func r109provTypedNilForms() map[string]interface{} {
	return map[string]interface{}{
		"nilValidator":    (*schema.JSONSchemaValidator)(nil),
		"nilStruct":       (*schema.StructValidator)(nil),
		"nilSimple":       (*schema.SimpleJSONSchema)(nil),
		"nilSimpleStruct": (*schema.SimpleStructSchema)(nil),
		"nilOrdered":      (*schema.OrderedSchema)(nil),
		"nilMap":          map[string]interface{}(nil),
	}
}

func r109provBodies(key string, method string, opts func() *provider.GenerateOptions) ([]string, error) {
	var n int64
	bodies := &r108provBodies{}
	srv := r108provServer(&n, bodies)
	defer srv.Close()
	lm, err := r108provModel(key, srv.URL)
	if err != nil || lm == nil {
		return nil, fmt.Errorf("no model: %v", err)
	}
	_ = r108provRun(lm, method, opts())
	out := make([]string, len(bodies.list))
	for i, b := range bodies.list {
		out[i] = r109provBoundary.ReplaceAllString(b, "--BOUNDARY")
	}
	return out, nil
}

// r109provBoundary is the random multipart boundary of a form body (prodia).
var r109provBoundary = regexp.MustCompile(`--[0-9a-f]{40,}`)

// TestR109provTypedNilSchemaBodyEqualsNoSchema: for every language-model key,
// DoGenerate and DoStream with a typed nil schema wrapper on
// ResponseFormat.Schema (types json and json_schema) or on a tool's
// Parameters send the same request body as with no schema.
func TestR109provTypedNilSchemaBodyEqualsNoSchema(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every provider")
	}
	forms := r109provTypedNilForms()
	var names []string
	for n := range forms {
		names = append(names, n)
	}
	sort.Strings(names)
	type shape struct {
		name string
		mk   func(s interface{}) *provider.GenerateOptions
	}
	shapes := []shape{
		{"rf-json", func(s interface{}) *provider.GenerateOptions {
			o := r108provBase()
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: s}
			return o
		}},
		{"rf-json_schema", func(s interface{}) *provider.GenerateOptions {
			o := r108provBase()
			o.ResponseFormat = &provider.ResponseFormat{Type: "json_schema", Name: "out", Schema: s}
			return o
		}},
		{"tool", func(s interface{}) *provider.GenerateOptions {
			o := r108provBase()
			o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: s}}
			return o
		}},
	}
	for _, key := range r108provAllKeys() {
		key := key
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"generate", "stream"} {
				for _, sh := range shapes {
					want, err := r109provBodies(key, method, func() *provider.GenerateOptions { return sh.mk(nil) })
					if err != nil {
						t.Skip(err)
					}
					for _, n := range names {
						got, _ := r109provBodies(key, method, func() *provider.GenerateOptions { return sh.mk(forms[n]) })
						if strings.Join(got, "\n") != strings.Join(want, "\n") {
							t.Errorf("%s %s %s: body differs from no schema\n got: %.400s\nwant: %.400s", method, sh.name, n, strings.Join(got, "|"), strings.Join(want, "|"))
						}
					}
				}
			}
		})
	}
}
