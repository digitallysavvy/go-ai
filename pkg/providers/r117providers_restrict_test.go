package providers_test

// Round 117, providers slice, items 2 and 3: tool restriction shapes, mutated
// at every node of the value tree.
//
// Each shape is a restriction a caller writes (allowedTools, MCP server tool
// configuration, domain filters of provider-defined tools, ...) through one
// entry point of one provider. The valid value is sent first: its wire must
// contain every marker. Then, at every path of the value tree, the value is
// replaced by each wrong kind / emptied / deleted, and an unknown key is added
// at every object. The oracle for each mutant:
//
//	error with zero requests                       ok
//	the tool is absent from the wire (dropped)     ok (the request has no wider tool access)
//	otherwise every marker must still be on the wire (the restriction is intact)
//
// A mutant that sends the tool without a marker is a restriction the SDK
// widened. R117_RESTRICT_TSV=<file> writes every violation.

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
)

type r117rsShape struct {
	dir     string
	ctor    string // provider method returning the language model ("" = LanguageModel)
	label   string
	v0      interface{}
	build   func(v interface{}) *provider.GenerateOptions
	markers []string
	tool    string // substring that shows the restricted tool is on the wire
}

func r117rsFn(names ...string) []types.Tool {
	var out []types.Tool
	for _, n := range names {
		out = append(out, types.Tool{Name: n, Description: "d", Parameters: map[string]interface{}{"type": "object"}})
	}
	return out
}

func r117rsPO(fam string, v interface{}) *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: r117rsFn("t1", "t2"), ProviderOptions: map[string]interface{}{fam: v}}
}

func r117rsTool(id string, args interface{}) *provider.GenerateOptions {
	m, _ := args.(map[string]interface{})
	return &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: []types.Tool{
		{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: id[strings.Index(id, ".")+1:], ProviderArgs: m},
	}}
}

func l(v ...interface{}) []interface{} { return v }
func o(kv ...interface{}) map[string]interface{} {
	m := map[string]interface{}{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func r117rsShapes() []r117rsShape {
	toolOf := func(id string) func(v interface{}) *provider.GenerateOptions {
		return func(v interface{}) *provider.GenerateOptions { return r117rsTool(id, v) }
	}
	return []r117rsShape{
		{"openai", "ResponsesModel", "openai allowedTools", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions { return r117rsPO("openai", o("allowedTools", v)) }, []string{"allowed_tools"}, `"t2"`},
		{"openai", "ResponsesModel", "openai.mcp allowedTools list", o("serverLabel", "lbl", "serverUrl", "https://m.example/mcp", "allowedTools", l("only_this"), "requireApproval", "always"),
			toolOf("openai.mcp"), []string{"allowed_tools", "require_approval"}, `"mcp"`},
		{"openai", "ResponsesModel", "openai.mcp allowedTools filter", o("serverLabel", "lbl", "serverUrl", "https://m.example/mcp", "allowedTools", o("readOnly", true, "toolNames", l("only_this")), "requireApproval", o("never", o("toolNames", l("safe_tool")))),
			toolOf("openai.mcp"), []string{"allowed_tools", "read_only", "require_approval"}, `"mcp"`},
		{"openai", "ResponsesModel", "openai.web_search filters", o("filters", o("allowedDomains", l("restrict.example")), "searchContextSize", "low", "externalWebAccess", false, "userLocation", o("type", "approximate", "country", "ZZ")),
			toolOf("openai.web_search"), []string{"allowed_domains", "search_context_size", "user_location", "external_web_access"}, `web_search`},
		{"openai", "ResponsesModel", "openai.file_search", o("vectorStoreIds", l("vs_restrict"), "maxNumResults", float64(7), "filters", o("key", "a", "type", "eq", "value", "restrictval"), "ranking", o("ranker", "rk", "scoreThreshold", 0.5)),
			toolOf("openai.file_search"), []string{"vector_store_ids", "max_num_results", "filters", "ranking_options"}, `file_search`},
		{"openai", "ResponsesModel", "openai.code_interpreter", o("container", o("fileIds", l("file_r"), "networkPolicy", o("type", "allowlist", "allowedDomains", l("restrict.example")))),
			toolOf("openai.code_interpreter"), []string{"allowed_domains", "file_ids"}, `code_interpreter`},
		{"openai", "ResponsesModel", "openai.shell", o("environment", o("type", "containerAuto", "networkPolicy", o("type", "allowlist", "allowedDomains", l("restrict.example")), "memoryLimit", "1g")),
			toolOf("openai.shell"), []string{"allowed_domains", "memory_limit"}, `shell`},
		{"openai", "ResponsesModel", "openai.shell secrets and skills", o("environment", o("type", "containerAuto", "fileIds", l("file_r"),
			"networkPolicy", o("type", "allowlist", "allowedDomains", l("restrict.example"), "domainSecrets", l(o("domain", "restrict.example", "name", "nmzz", "value", "valzz"))),
			"skills", l(o("type", "inline", "name", "skillzz", "description", "dd", "source", o("type", "base64", "mediaType", "application/zip", "data", "QUJD"))))),
			toolOf("openai.shell"), []string{"allowed_domains", "domain_secrets", "file_ids", "skills"}, `shell`},
		{"openai", "ResponsesModel", "openai.image_generation", o("inputImageMask", o("fileId", "f1"), "size", "1024x1024", "quality", "low", "moderation", "low"),
			toolOf("openai.image_generation"), []string{"input_image_mask", "size", "quality", "moderation"}, `image_generation`},
		{"openai", "ResponsesModel", "openai.web_search_preview", o("searchContextSize", "low", "userLocation", o("type", "approximate", "city", "Zzville")),
			toolOf("openai.web_search_preview"), []string{"search_context_size", "user_location"}, `web_search_preview`},
		{"openai", "ResponsesModel", "openai.local_shell", o(),
			toolOf("openai.local_shell"), nil, `local_shell`},
		{"openai", "ResponsesModel", "openai function tool options", o("openai", o("namespace", o("name", "nszz", "description", "dd"), "outputSchema", o("type", "object"))),
			func(v interface{}) *provider.GenerateOptions {
				return &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: v}}}
			}, []string{"namespace", "output_schema"}, `"t1"`},
		{"anthropic", "", "anthropic mcpServers", l(o("type", "url", "name", "srv", "url", "https://m.example/mcp", "toolConfiguration", o("enabled", true, "allowedTools", l("only_this")))),
			func(v interface{}) *provider.GenerateOptions { return r117rsPO("anthropic", o("mcpServers", v)) }, []string{"allowed_tools", "name"}, `mcp`},
		{"anthropic", "", "anthropic web_search_20250305", o("maxUses", float64(3), "allowedDomains", l("restrict.example"), "blockedDomains", l("blocked.example"), "userLocation", o("type", "approximate", "country", "ZZ")),
			toolOf("anthropic.web_search_20250305"), []string{"allowed_domains", "blocked_domains", "user_location"}, `web_search`},
		{"anthropic", "", "anthropic web_fetch_20250910", o("maxUses", float64(3), "allowedDomains", l("restrict.example"), "blockedDomains", l("blocked.example"), "maxContentTokens", float64(77)),
			toolOf("anthropic.web_fetch_20250910"), []string{"allowed_domains", "blocked_domains", "max_content_tokens"}, `web_fetch`},
		{"anthropic", "", "anthropic function tool options", o("anthropic", o("allowedCallers", l("direct"), "deferLoading", true, "eagerInputStreaming", true)),
			func(v interface{}) *provider.GenerateOptions {
				return &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: v}}}
			}, []string{"allowed_callers", "defer_loading"}, `"t1"`},
		{"azure", "ResponsesModel", "azure allowedTools", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions { return r117rsPO("azure", o("allowedTools", v)) }, []string{"allowed_tools"}, `"t2"`},
		{"azure", "ResponsesModel", "azure allowedTools next to openai options", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions {
				g := r117rsPO("azure", o("allowedTools", v))
				g.ProviderOptions["openai"] = o("user", "u1")
				return g
			}, []string{"allowed_tools"}, `"t2"`},
		{"azure", "ResponsesModel", "azure allowedTools under openai", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions { return r117rsPO("openai", o("allowedTools", v)) }, []string{"allowed_tools"}, `"t2"`},
		{"openresponses", "", "openresponses allowedTools", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions { return r117rsPO("openResponses", o("allowedTools", v)) }, []string{"allowed_tools"}, `"t2"`},
		{"openresponses", "", "openresponses allowedTools next to openai options", o("mode", "required", "toolNames", l("t1")),
			func(v interface{}) *provider.GenerateOptions {
				g := r117rsPO("openResponses", o("allowedTools", v))
				g.ProviderOptions["openai"] = o("user", "u1")
				return g
			}, []string{"allowed_tools"}, `"t2"`},
		{"xai", "", "xai.mcp", o("serverUrl", "https://m.example/mcp", "serverLabel", "lbl", "allowedTools", l("only_this")),
			toolOf("xai.mcp"), []string{"allowed_tools", "server_label"}, `mcp`},
		{"xai", "", "xai.web_search", o("allowedDomains", l("restrict.example"), "enableImageUnderstanding", true),
			toolOf("xai.web_search"), []string{"allowed_domains"}, `web_search`},
		{"xai", "", "xai.web_search excluded", o("excludedDomains", l("blocked.example")),
			toolOf("xai.web_search"), []string{"excluded_domains"}, `web_search`},
		{"xai", "", "xai.x_search", o("allowedXHandles", l("handlezz"), "fromDate", "2020-01-01"),
			toolOf("xai.x_search"), []string{"allowed_x_handles", "from_date"}, `x_search`},
		{"xai", "", "xai.file_search", o("vectorStoreIds", l("vs_restrict"), "maxNumResults", float64(7)),
			toolOf("xai.file_search"), []string{"vector_store_ids", "max_num_results"}, `file_search`},
		{"google", "Interactions", "google.mcp_server", o("url", "https://m.example/mcp", "name", "srv", "allowedTools", l("only_this")),
			toolOf("google.mcp_server"), []string{"allowed_tools", "name"}, `mcp_server`},
		{"google", "Interactions", "google.google_search", o("searchTypes", o("webSearch", o())),
			toolOf("google.google_search"), []string{"web_search"}, `google_search`},
		{"google", "Interactions", "google.computer_use", o("excludedPredefinedFunctions", l("click_at"), "environment", "browser"),
			toolOf("google.computer_use"), []string{"excludedPredefinedFunctions", "environment"}, `computer_use`},
		{"google", "Interactions", "google.file_search", o("fileSearchStoreNames", l("store_r"), "topK", float64(7)),
			toolOf("google.file_search"), []string{"file_search_store_names", "top_k"}, `file_search`},
		// round 117 CR phase (item 5): the shapes the verifier listed as not run.
		{"googlevertex", "Interactions", "googlevertex.mcp_server", o("url", "https://m.example/mcp", "name", "srv", "allowedTools", l("only_this")),
			toolOf("google.mcp_server"), []string{"allowed_tools", "name"}, `mcp_server`},
		{"googlevertex", "Interactions", "googlevertex.google_search", o("searchTypes", o("webSearch", o())),
			toolOf("google.google_search"), []string{"web_search"}, `google_search`},
		{"googlevertex", "Interactions", "googlevertex.computer_use", o("excludedPredefinedFunctions", l("click_at"), "environment", "browser"),
			toolOf("google.computer_use"), []string{"excludedPredefinedFunctions", "environment"}, `computer_use`},
		{"googlevertex", "Interactions", "googlevertex.file_search", o("fileSearchStoreNames", l("store_r"), "topK", float64(7)),
			toolOf("google.file_search"), []string{"file_search_store_names", "top_k"}, `file_search`},
		{"mistral", "ConversationModel", "mistral.web_search (no args)", o(),
			toolOf("mistral.web_search"), []string{"web_search"}, `web_search`},
		{"mistral", "ConversationModel", "mistral.web_search_premium (no args)", o(),
			toolOf("mistral.web_search_premium"), []string{"web_search_premium"}, `web_search_premium`},
	}
}

// r117rsMutants lists every mutant of v at every path.
func r117rsMutants(v interface{}) (out []struct {
	path string
	val  interface{}
}) {
	add := func(p string, x interface{}) {
		out = append(out, struct {
			path string
			val  interface{}
		}{p, x})
	}
	wrongs := func() map[string]interface{} {
		return map[string]interface{}{"null": nil, "true": true, "num": float64(7), "str": "zzbogus", "emptystr": "", "emptylist": []interface{}{}, "emptyobj": map[string]interface{}{}, "numlist": []interface{}{float64(1)}, "objzz": map[string]interface{}{"zz": float64(1)}}
	}
	var walk func(prefix string, rebuild func(x interface{}) interface{}, cur interface{})
	walk = func(prefix string, rebuild func(x interface{}) interface{}, cur interface{}) {
		for name, w := range wrongs() {
			if reflect.DeepEqual(w, cur) {
				continue
			}
			add(prefix+"=>"+name, rebuild(w))
		}
		switch c := cur.(type) {
		case map[string]interface{}:
			add(prefix+"+unknownKey", rebuild(r117rsWith(c, "zzUnknown", "x")))
			keys := make([]string, 0, len(c))
			for k := range c {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				k := k
				// deleting a key is a different input (no restriction written), not a mutant
				walk(prefix+"."+k, func(x interface{}) interface{} { return rebuild(r117rsWith(c, k, x)) }, c[k])
			}
		case []interface{}:
			for i := range c {
				i := i
				walk(fmt.Sprintf("%s[%d]", prefix, i), func(x interface{}) interface{} {
					cp := append([]interface{}{}, c...)
					cp[i] = x
					return rebuild(cp)
				}, c[i])
			}
		}
	}
	walk("$", func(x interface{}) interface{} { return x }, v)
	return out
}

func r117rsWith(m map[string]interface{}, k string, v interface{}) map[string]interface{} {
	cp := map[string]interface{}{}
	for kk, vv := range m {
		cp[kk] = vv
	}
	cp[k] = v
	return cp
}

// r117rsWritesNothing: a null (TS nullish: not set) or an empty object (a
// record with no restriction in it) is the caller writing no restriction.
func r117rsWritesNothing(path string) bool {
	return strings.HasSuffix(path, "=>null") || strings.HasSuffix(path, "=>emptyobj")
}

// r117rsAccepted: mutants that send the tool without a marker key because the
// new value legitimately names another form of the same option.
var r117rsAccepted = map[string]string{
	"openai function tool options\t$.openai=>objzz":             "an openai member with only an unknown key: nothing to apply",
	"openai function tool options\t$=>objzz":                    "an options object with no openai family: another provider's options",
	"anthropic function tool options\t$=>objzz":                 "an options object with no anthropic family: another provider's options",
	"openai.code_interpreter\t$.container=>emptystr":            "container is string | {fileIds, networkPolicy}: a string is a container id (TS)",
	"openai.code_interpreter\t$.container=>str":                 "container is string | {fileIds, networkPolicy}: a string is a container id (TS)",
	"openai.mcp allowedTools filter\t$.allowedTools=>emptylist": "allowedTools [] is the explicit empty list (nothing allowed); readOnly belongs to the object form",
}

func r117rsRun(rig *r116rig, lm provider.LanguageModel, opts *provider.GenerateOptions) (reqs int, wire string, err error) {
	rig.srv.mu.Lock()
	rig.srv.reqs = nil
	rig.srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	pnc, hang := confGuard("rs", 8*time.Second, func() { _, err = lm.DoGenerate(ctx, opts) })
	if pnc != "" || hang != "" {
		err = fmt.Errorf("PANIC/HANG %s %s", pnc, hang)
	}
	reqs = len(rig.srv.Requests())
	wire = confBodies(rig.srv.Requests())
	return
}

func TestR117providersRestrictionShapes(t *testing.T) {
	if testing.Short() {
		t.Skip("runs five providers")
	}
	var rows []string
	checked := 0
	rigs := map[string]*r116rig{}
	defer func() {
		for _, r := range rigs {
			r.stop()
		}
	}()
	for _, sh := range r117rsShapes() {
		rig := rigs[sh.dir]
		if rig == nil {
			var err error
			if sh.dir == "googlevertex" {
				// express mode (the conformance key) has no Interactions
				srv := newConfServer(confOK)
				vp, verr := googlevertex.New(googlevertex.Config{AccessToken: confSecret(), Project: "conf-project", Location: "us-central1", BaseURL: srv.URL})
				if verr != nil {
					t.Fatalf("%s: %v", sh.dir, verr)
				}
				rig = &r116rig{dir: sh.dir, srv: srv, p: vp, url: srv.URL}
			} else if rig, err = r116newRig(sh.dir); err != nil {
				t.Fatalf("%s: %v", sh.dir, err)
			}
			rigs[sh.dir] = rig
		}
		ctor := sh.ctor
		if ctor == "" {
			ctor = "LanguageModel"
		}
		mt := reflect.ValueOf(rig.p).MethodByName(ctor)
		if !mt.IsValid() {
			t.Fatalf("%s: no %s", sh.dir, ctor)
		}
		out := mt.Call([]reflect.Value{reflect.ValueOf("m")})
		lm, _ := out[0].Interface().(provider.LanguageModel)
		if lm == nil {
			t.Fatalf("%s %s: no model: %v", sh.dir, ctor, out[1].Interface())
		}
		reqs, base, err := r117rsRun(rig, lm, sh.build(sh.v0))
		if reqs == 0 {
			t.Errorf("%s: the valid value sent no request: %v", sh.label, err)
			continue
		}
		for _, m := range sh.markers {
			if !strings.Contains(base, m) {
				t.Errorf("%s: valid value lacks marker %q on the wire: %s", sh.label, m, base)
			}
		}
		first := sh.build(sh.v0)
		rootMap := len(first.Tools) > 0 && first.Tools[0].ProviderID != ""
		for _, mu := range r117rsMutants(sh.v0) {
			if rootMap && !strings.Contains(mu.path, ".") && !strings.Contains(mu.path, "[") && !strings.HasSuffix(mu.path, "+unknownKey") {
				continue // the args of a provider-defined tool are a map by type
			}
			checked++
			reqs, wire, err := r117rsRun(rig, lm, sh.build(mu.val))
			switch {
			case err != nil && reqs == 0:
			case reqs == 0:
				rows = append(rows, fmt.Sprintf("%s\t%s\tno request and no error", sh.label, mu.path))
			case !strings.Contains(wire, sh.tool):
			default:
				var lost []string
				for _, m := range sh.markers {
					if !strings.Contains(wire, m) {
						lost = append(lost, m)
					}
				}
				if len(lost) > 0 && !r117rsWritesNothing(mu.path) && r117rsAccepted[sh.label+"\t"+mu.path] == "" {
					rows = append(rows, fmt.Sprintf("%s\t%s\tsent without %v", sh.label, mu.path, lost))
				}
			}
		}
	}
	sort.Strings(rows)
	if outp := os.Getenv("R117_RESTRICT_TSV"); outp != "" {
		_ = os.WriteFile(outp, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d mutants checked, %d violations", checked, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d violations; first: %s", len(rows), rows[0])
	}
}
