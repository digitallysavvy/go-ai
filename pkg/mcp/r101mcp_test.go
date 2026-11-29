package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// r101mcpRoundTrip decodes in into out (after the result-shape validation the
// client runs) and returns the marshaled value.
func r101mcpRoundTrip(t *testing.T, method, in string, out interface{}) string {
	t.Helper()
	if err := validateMCPResultShape(method, json.RawMessage(in)); err != nil {
		t.Fatalf("%s: validate: %v", in, err)
	}
	if err := unmarshalPlainJSON([]byte(in), out); err != nil {
		t.Fatalf("%s: decode: %v", in, err)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func r101mcpHas(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s does not contain %s", got, w)
		}
	}
}

// TS UnknownContentSchema and the known content schemas are loose objects:
// members the schema does not constrain pass through with any value, even when
// the Go struct declares a typed field of that name.
func TestR101mcpCallToolResultContentKeepsLooseMembersOfAnyType(t *testing.T) {
	var r CallToolResult
	got := r101mcpRoundTrip(t, "tools/call",
		`{"content":[{"type":"foo","_meta":5,"resource":"x","metadata":5},{"type":"text","text":"a","_meta":"x","title":5,"uri":5}]}`, &r)
	r101mcpHas(t, got, `"_meta":5`, `"resource":"x"`, `"metadata":5`, `"_meta":"x"`, `"title":5`, `"uri":5`)
	if err := validateCallToolResult(&r); err != nil {
		t.Fatal(err)
	}
	// A resource block must still carry a resource object.
	var bad CallToolResult
	if err := unmarshalPlainJSON([]byte(`{"content":[{"type":"resource","resource":"x"}]}`), &bad); err != nil {
		t.Fatal(err)
	}
	if err := validateCallToolResult(&bad); err == nil {
		t.Fatal("a resource block with a string resource was accepted")
	}
}

// PromptMessageSchema content is a loose object: title, uri and the like of
// another type stay, and so do null members.
func TestR101mcpPromptContentKeepsMistypedAndNullMembers(t *testing.T) {
	var r GetPromptResult
	got := r101mcpRoundTrip(t, "prompts/get",
		`{"messages":[{"role":"user","content":{"type":"text","text":"a","title":5,"uri":5,"description":null,"annotations":{"a":1}}}]}`, &r)
	r101mcpHas(t, got, `"title":5`, `"uri":5`, `"description":null`, `"annotations":{"a":1}`)
	if r.Messages[0].Content.Extra["title"] != float64(5) {
		t.Fatalf("extra = %v", r.Messages[0].Content.Extra)
	}
}

// ResourceSchema, ResourceTemplateSchema, PromptSchema and the resource
// contents schemas are loose objects too: _meta / metadata / template of any
// type pass through.
func TestR101mcpListItemsKeepMistypedLooseMembers(t *testing.T) {
	var res ListResourcesResult
	r101mcpHas(t, r101mcpRoundTrip(t, "resources/list", `{"resources":[{"uri":"a","name":"b","_meta":5,"metadata":null}]}`, &res),
		`"_meta":5`, `"metadata":null`)
	var tpl ListResourceTemplatesResult
	r101mcpHas(t, r101mcpRoundTrip(t, "resources/templates/list", `{"resourceTemplates":[{"uriTemplate":"a","name":"b","_meta":"x"}]}`, &tpl),
		`"_meta":"x"`)
	var prompts ListPromptsResult
	r101mcpHas(t, r101mcpRoundTrip(t, "prompts/list", `{"prompts":[{"name":"a","template":5,"metadata":"x"}]}`, &prompts),
		`"template":5`, `"metadata":"x"`)
	var read ReadResourceResult
	got := r101mcpRoundTrip(t, "resources/read", `{"contents":[{"uri":"a","text":"t","_meta":5}]}`, &read)
	r101mcpHas(t, got, `"_meta":5`, `"text":"t"`)
	// The embedded resource of a tool result decodes with a mistyped _meta.
	var call CallToolResult
	r101mcpRoundTrip(t, "tools/call", `{"content":[{"type":"resource","resource":{"uri":"a","text":"t","_meta":5}}]}`, &call)
	if call.Content[0].Resource == nil || call.Content[0].Resource.Text != "t" {
		t.Fatalf("resource = %+v", call.Content[0].Resource)
	}
	if err := validateCallToolResult(&call); err != nil {
		t.Fatal(err)
	}
}

// TS ResourceSchema.size is z.number(): 1.5 does not fail the list and stays
// readable (and re-encoded) through Extra; 1e400 is Infinity in JS, which
// z.number() rejects.
func TestR101mcpResourceSizeKeepsFractionAndRejectsInfinity(t *testing.T) {
	var res ListResourcesResult
	got := r101mcpRoundTrip(t, "resources/list", `{"resources":[{"uri":"a","name":"b","size":1.5},{"uri":"c","name":"d","size":2e3}]}`, &res)
	if res.Resources[0].Size != nil || res.Resources[0].Extra["size"] != 1.5 {
		t.Fatalf("fractional size: %+v", res.Resources[0])
	}
	if res.Resources[1].Size == nil || *res.Resources[1].Size != 2000 {
		t.Fatalf("size = %v", res.Resources[1].Size)
	}
	r101mcpHas(t, got, `"size":1.5`, `"size":2000`)
	for _, size := range []string{"1e400", "-1e400"} {
		in := `{"resources":[{"uri":"a","name":"b","size":` + size + `}]}`
		if err := validateMCPResultShape("resources/list", json.RawMessage(in)); err == nil {
			t.Errorf("size %s accepted", size)
		}
	}
	if err := validateMCPResultShape("resources/list", json.RawMessage(`{"resources":[{"uri":"a","name":"b","size":1e-400}]}`)); err != nil {
		t.Errorf("size 1e-400 (0 in JS) rejected: %v", err)
	}
}

// TS ListToolsResultSchema and the other result schemas extend ResultSchema, a
// loose object with resultType and _meta: client.listTools() and the rest
// return the result with those and any other key the server sent.
func TestR101mcpResultsKeepResultTypeMetaAndExtraKeys(t *testing.T) {
	c, _ := r85toolsSetup(t,
		`{"resultType":"complete","tools":[],"_meta":{"a":1},"extra":{"b":2}}`,
		`{"resultType":"complete","resources":[],"extra":1}`,
		`{"resultType":"complete","contents":[],"_meta":{"c":1},"extra":2}`,
		`{"resultType":"complete","resourceTemplates":[],"extra":3}`,
		`{"resultType":"complete","prompts":[],"extra":4}`,
		`{"resultType":"complete","messages":[],"_meta":{"d":1},"extra":5}`,
		`{"resultType":"complete","completion":{"values":["x"],"total":1,"extra":6},"_meta":{"e":1},"extra":7}`,
	)
	ctx := t.Context()
	tools, err := c.ListToolsWithCursor(ctx, "")
	if err != nil || tools.ResultType != "complete" || tools.Meta["a"] != float64(1) || !reflect.DeepEqual(tools.Extra, map[string]interface{}{"extra": map[string]interface{}{"b": float64(2)}}) {
		t.Fatalf("tools: %+v %v", tools, err)
	}
	if b, _ := json.Marshal(tools); !strings.Contains(string(b), `"extra":{"b":2}`) || !strings.Contains(string(b), `"resultType":"complete"`) {
		t.Fatalf("marshaled tools = %s", b)
	}
	resources, err := c.ListResourcesWithCursor(ctx, "")
	if err != nil || resources.ResultType != "complete" || resources.Extra["extra"] != float64(1) {
		t.Fatalf("resources: %+v %v", resources, err)
	}
	read, err := c.ReadResource(ctx, "u")
	if err != nil || read.ResultType != "complete" || read.Meta["c"] != float64(1) || read.Extra["extra"] != float64(2) {
		t.Fatalf("read: %+v %v", read, err)
	}
	templates, err := c.ListResourceTemplates(ctx)
	if err != nil || templates.ResultType != "complete" || templates.Extra["extra"] != float64(3) {
		t.Fatalf("templates: %+v %v", templates, err)
	}
	prompts, err := c.ListPromptsWithCursor(ctx, "")
	if err != nil || prompts.ResultType != "complete" || prompts.Extra["extra"] != float64(4) {
		t.Fatalf("prompts: %+v %v", prompts, err)
	}
	prompt, err := c.GetPrompt(ctx, "p", nil)
	if err != nil || prompt.ResultType != "complete" || prompt.Metadata["d"] != float64(1) || prompt.Extra["extra"] != float64(5) {
		t.Fatalf("prompt: %+v %v", prompt, err)
	}
}

// completion/complete results carry _meta and loose keys too (the completion
// object is z.object().loose()).
func TestR101mcpCompleteResultKeepsMetaAndExtraKeys(t *testing.T) {
	var r CompleteResult
	got := r101mcpRoundTrip(t, "completion/complete",
		`{"resultType":"complete","completion":{"values":["x"],"total":1,"hasMore":true,"extra":6},"_meta":{"e":1},"other":7}`, &r)
	if r.Meta["e"] != float64(1) || r.Extra["other"] != float64(7) || r.Completion.Extra["extra"] != float64(6) || r.Completion.Total == nil || *r.Completion.Total != 1 {
		t.Fatalf("result = %+v", r)
	}
	r101mcpHas(t, got, `"_meta":{"e":1}`, `"other":7`, `"extra":6`, `"hasMore":true`)
}

// TS client.initializeResult returns the parsed InitializeResult (a loose
// object with _meta and resultType), and a server/discover result keeps its
// loose keys.
func TestR101mcpInitializeAndDiscoverResultsKeepLooseKeys(t *testing.T) {
	var init InitializeResult
	got := r101mcpRoundTrip(t, "initialize",
		`{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"s","version":"1"},"_meta":{"m":1},"resultType":"complete","extra":true}`, &init)
	if init.Meta["m"] != float64(1) || init.ResultType != "complete" || init.Extra["extra"] != true {
		t.Fatalf("initialize = %+v", init)
	}
	r101mcpHas(t, got, `"_meta":{"m":1}`, `"extra":true`)
	var disc DiscoverResult
	r101mcpRoundTrip(t, "server/discover", `{"supportedVersions":["2026-07-28"],"capabilities":{},"extra":1}`, &disc)
	if disc.Extra["extra"] != float64(1) {
		t.Fatalf("discover = %+v", disc)
	}
}

// TS applyDiscoverResult stores `serverInfo as Configuration`: the whole
// object, with a non-string title and loose keys.
func TestR101mcpDiscoverServerInfoKeepsLooseKeys(t *testing.T) {
	var disc DiscoverResult
	r101mcpRoundTrip(t, "server/discover",
		`{"supportedVersions":["2026-07-28"],"capabilities":{},"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"s","version":"1","title":7,"icons":[1]}}}`, &disc)
	info, ok := DiscoverResultServerInfo(disc)
	if !ok || info.Title != "" {
		t.Fatalf("info = %+v ok=%v", info, ok)
	}
	if info.Extra()["title"] != float64(7) || !reflect.DeepEqual(info.Extra()["icons"], []interface{}{float64(1)}) {
		t.Fatalf("extra = %v", info.Extra())
	}
}

// ListAllTools still follows nextCursor now that ListToolsResult has its own
// decoder.
func TestR101mcpListAllToolsFollowsNextCursor(t *testing.T) {
	c, tr := r85toolsSetup(t,
		`{"resultType":"complete","tools":[{"name":"a","inputSchema":{"type":"object"}}],"nextCursor":""}`,
		`{"resultType":"complete","tools":[{"name":"b","inputSchema":{"type":"object"}}]}`,
	)
	tools, err := c.ListAllTools(t.Context())
	if err != nil || len(tools) != 2 || tools[0].Name != "a" || tools[1].Name != "b" {
		t.Fatalf("tools = %+v err = %v", tools, err)
	}
	_ = tr
}
