package providers_test

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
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
		// Zero wrappers (round-109 integrator: one predicate, schema.IsNoneValue):
		// a wrapper that holds no validator, no schema map or no struct type is
		// no schema too.
		"zeroSimple":       &schema.SimpleJSONSchema{},
		"zeroSimpleStruct": &schema.SimpleStructSchema{},
		"zeroValidator":    &schema.JSONSchemaValidator{},
		"simpleNilMap":     schema.NewSimpleJSONSchema(nil),
		"zeroStruct":       &schema.StructValidator{},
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
	runErr := r108provRun(lm, method, opts())
	out := make([]string, len(bodies.list))
	for i, b := range bodies.list {
		out[i] = r109provBoundary.ReplaceAllString(b, "--BOUNDARY")
	}
	// No request reached the server: report the run error (a transport
	// failure, e.g. exhausted ephemeral ports) instead of an empty body list
	// that would equal the "no schema" list.
	if len(out) == 0 && runErr != nil {
		return nil, fmt.Errorf("run failed: %w", runErr)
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
						got, err := r109provBodies(key, method, func() *provider.GenerateOptions { return sh.mk(forms[n]) })
						if err != nil {
							t.Fatalf("%s %s %s: %v", method, sh.name, n, err)
						}
						if strings.Join(got, "\n") != strings.Join(want, "\n") {
							t.Errorf("%s %s %s: body differs from no schema\n got: %.400s\nwant: %.400s", method, sh.name, n, strings.Join(got, "|"), strings.Join(want, "|"))
						}
					}
					// A zero *schema.OrderedSchema is the empty schema {} (its
					// documented meaning, pinned by TestR109coreIsNone): it must
					// build the same request as an empty schema map, never
					// "schema": null.
					// Both may be rejected before any request (moonshot MFJS needs
					// type "object"): then the errors must be the same.
					wantEmpty, errEmpty := r109provBodies(key, method, func() *provider.GenerateOptions { return sh.mk(map[string]interface{}{}) })
					gotOrdered, errOrdered := r109provBodies(key, method, func() *provider.GenerateOptions { return sh.mk(&schema.OrderedSchema{}) })
					if (errEmpty != nil || errOrdered != nil) && fmt.Sprint(errEmpty) != fmt.Sprint(errOrdered) {
						t.Errorf("%s %s zeroOrdered: error %v, empty schema map: %v", method, sh.name, errOrdered, errEmpty)
					}
					if strings.Join(gotOrdered, "\n") != strings.Join(wantEmpty, "\n") {
						t.Errorf("%s %s zeroOrdered: body differs from an empty schema map\n got: %.400s\nwant: %.400s", method, sh.name, strings.Join(gotOrdered, "|"), strings.Join(wantEmpty, "|"))
					}
				}
			}
		})
	}
}

// ---- self-referencing values at the %v / fmt.Sprint error sites ----
//
// The round-108 sweep put a self-referencing value in the top level of each
// option (and on schemas); it never reached the options that are read one
// level down and printed with %v in an error (perplexity reasoning.effort,
// web_search filters, skills; bedrock guardContentQualifiers entries) nor the
// tool-result values printed with %v after an encode failure. Each probe runs
// in a child process: a fatal stack overflow fails the probe, an error return
// or a request sent both pass.

func r109provCycMap() map[string]interface{} {
	m := map[string]interface{}{}
	m["self"] = m
	return m
}

func r109provCycSlice() []interface{} {
	s := make([]interface{}, 1)
	s[0] = s
	return s
}

type r109provCase struct {
	key  string
	name string
	opts func(cyc interface{}) *provider.GenerateOptions
}

func r109provToolResultOpts(kind string) func(cyc interface{}) *provider.GenerateOptions {
	return func(cyc interface{}) *provider.GenerateOptions {
		o := r108provBase()
		res := types.ToolResultContent{ToolCallID: "c1", ToolName: "t"}
		switch kind {
		case "legacy":
			res.Result = cyc
		default:
			res.Output = &types.ToolResultOutput{Type: types.ToolResultOutputType(kind), Value: cyc}
		}
		o.Prompt = types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
			{Role: types.RoleTool, Content: []types.ContentPart{res}},
		}}
		return o
	}
}

func r109provPerplexity(po func(cyc interface{}) map[string]interface{}) func(cyc interface{}) *provider.GenerateOptions {
	return func(cyc interface{}) *provider.GenerateOptions {
		o := r108provBase()
		o.ProviderOptions = map[string]interface{}{"perplexity": po(cyc)}
		return o
	}
}

func r109provCases() []r109provCase {
	var out []r109provCase
	for _, k := range []string{"perplexity"} {
		out = append(out,
			r109provCase{k, "reasoning.effort", r109provPerplexity(func(c interface{}) map[string]interface{} {
				return map[string]interface{}{"reasoning": map[string]interface{}{"effort": c}}
			})},
			r109provCase{k, "web_search.search_recency_filter", r109provPerplexity(func(c interface{}) map[string]interface{} {
				return map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "web_search", "filters": map[string]interface{}{"search_recency_filter": c}}}}
			})},
			r109provCase{k, "web_search.search_context_size", r109provPerplexity(func(c interface{}) map[string]interface{} {
				return map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "web_search", "search_context_size": c}}}
			})},
			r109provCase{k, "skills.builtin.name", r109provPerplexity(func(c interface{}) map[string]interface{} {
				return map[string]interface{}{"skills": []interface{}{map[string]interface{}{"type": "builtin", "name": c}}}
			})},
			r109provCase{k, "skills.type", r109provPerplexity(func(c interface{}) map[string]interface{} {
				return map[string]interface{}{"skills": []interface{}{map[string]interface{}{"type": c}}}
			})},
		)
	}
	for _, k := range []string{"bedrock", "bedrock-anthropic", "bedrock-mantle"} {
		out = append(out, r109provCase{k, "guardContentQualifiers", func(c interface{}) *provider.GenerateOptions {
			o := r108provBase()
			o.Prompt = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
				types.TextContent{Text: "hi", ProviderOptions: map[string]interface{}{"bedrock": map[string]interface{}{"guardContent": true, "guardContentQualifiers": []interface{}{c}}}},
			}}}}
			return o
		}})
	}
	for _, k := range []string{"open-responses.responses", "openai.responses", "xai.responses", "azure.responses", "openai.chat", "anthropic", "google", "bedrock", "mistral", "cohere", "deepseek", "groq", "gateway", "huggingface.responses", "perplexity"} {
		for _, kind := range []string{"text", "error-text", "error", "json", "error-json", "legacy"} {
			out = append(out, r109provCase{k, "toolresult-" + kind, r109provToolResultOpts(kind)})
		}
	}
	return out
}

// TestR109provSelfRefChild is the child process of one probe.
func TestR109provSelfRefChild(t *testing.T) {
	spec := os.Getenv("R109PROV_CASE")
	if spec == "" {
		t.Skip("child only")
	}
	debug.SetMaxStack(8 << 20)
	var n int64
	srv := r108provServer(&n, nil)
	defer srv.Close()
	for _, c := range r109provCases() {
		if c.key+"|"+c.name != spec {
			continue
		}
		lm, err := r108provModel(c.key, srv.URL)
		if err != nil || lm == nil {
			t.Skipf("no model: %v", err)
		}
		for _, cyc := range []interface{}{r109provCycMap(), r109provCycSlice()} {
			for _, method := range []string{"generate", "stream"} {
				_ = r108provRun(lm, method, c.opts(cyc))
			}
		}
		return
	}
	t.Fatalf("unknown case %q", spec)
}

func TestR109provSelfRefValuesAtErrorSites(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns one process per probe")
	}
	sem := make(chan struct{}, 4)
	for _, c := range r109provCases() {
		c := c
		t.Run(c.key+"/"+c.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			cmd := exec.Command(os.Args[0], "-test.run=^TestR109provSelfRefChild$")
			cmd.Env = append(os.Environ(), "R109PROV_CASE="+c.key+"|"+c.name, "BASETEN_API_KEY=k", "TENCENT_TOKENHUB_API_KEY=k")
			out, err := cmd.CombinedOutput()
			if err != nil {
				s := string(out)
				if len(s) > 600 {
					s = s[:600]
				}
				t.Errorf("child failed: %v\n%s", err, s)
			}
		})
	}
}
