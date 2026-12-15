package tools

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ported from packages/gateway/src/tool/{browserbase-fetch,browserbase-search,
// deepseek-fetch,deepseek-search,tako-search,parallel-search}.test.ts. TS
// safeValidateTypes(asSchema(tool.outputSchema)) is the Go JSON Schema
// validator over the tool's OutputSchema. Go validates only: TS also returns the
// parsed value, so the "result.value toEqual value" assertions are not made.

func tsToolJSON(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tsToolValidate(t *testing.T, s interface{}, valueJSON string) error {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(valueJSON), &v); err != nil {
		t.Fatal(err)
	}
	return schema.NewSimpleJSONSchema(tsToolJSON(t, s)).Validator().Validate(v)
}

func tsToolWant(t *testing.T, schemaMap map[string]interface{}, path ...string) interface{} {
	t.Helper()
	var cur interface{} = schemaMap
	for _, p := range path {
		m, ok := cur.(map[string]interface{})
		if !ok {
			t.Fatalf("path %v: %T is not an object", path, cur)
		}
		cur = m[p]
	}
	return cur
}

func tsToolOK(t *testing.T, s interface{}, valueJSON string, want bool) {
	t.Helper()
	err := tsToolValidate(t, s, valueJSON)
	if want && err != nil {
		t.Fatalf("%s rejected: %v", valueJSON, err)
	}
	if !want && err == nil {
		t.Fatalf("%s accepted, want rejected", valueJSON)
	}
}

func TestTSPortBrowserbaseTools(t *testing.T) {
	// TS: packages/gateway/src/tool/browserbase-fetch.test.ts :: browserbaseFetch > creates a provider-executed Browserbase Fetch tool
	t.Run("fetch creates a provider-executed tool", func(t *testing.T) {
		tool := NewBrowserbaseFetch(BrowserbaseFetchConfig{AllowRedirects: boolPtr(true), Format: "markdown", Proxies: boolPtr(true)}).ToTool()
		want := map[string]interface{}{"allowRedirects": true, "format": "markdown", "proxies": true}
		if tool.ProviderID != "gateway.browserbase_fetch" || !tool.ProviderExecuted || !reflect.DeepEqual(tool.ProviderArgs, want) {
			t.Fatalf("id=%q executed=%v args=%#v", tool.ProviderID, tool.ProviderExecuted, tool.ProviderArgs)
		}
	})
	// TS: packages/gateway/src/tool/browserbase-fetch.test.ts :: browserbaseFetch > describes all Browserbase Fetch API inputs
	t.Run("fetch describes all inputs", func(t *testing.T) {
		in := tsToolJSON(t, NewBrowserbaseFetch(BrowserbaseFetchConfig{}).ToTool().Parameters)
		if !reflect.DeepEqual(in["required"], []interface{}{"url"}) {
			t.Fatalf("required = %#v", in["required"])
		}
		if tsToolWant(t, in, "properties", "url", "type") != "string" || tsToolWant(t, in, "properties", "url", "description") != "URL of the page to fetch." {
			t.Fatalf("url = %#v", tsToolWant(t, in, "properties", "url"))
		}
		if tsToolWant(t, in, "properties", "allow_redirects", "type") != "boolean" ||
			tsToolWant(t, in, "properties", "allow_redirects", "description") != "Whether to follow HTTP redirects (default: false)." {
			t.Fatalf("allow_redirects = %#v", tsToolWant(t, in, "properties", "allow_redirects"))
		}
		for _, k := range []string{"allow_insecure_ssl", "proxies"} {
			if tsToolWant(t, in, "properties", k, "type") != "boolean" {
				t.Fatalf("%s = %#v", k, tsToolWant(t, in, "properties", k))
			}
		}
		if !reflect.DeepEqual(tsToolWant(t, in, "properties", "format", "enum"), []interface{}{"raw", "json", "markdown"}) {
			t.Fatalf("format enum = %#v", tsToolWant(t, in, "properties", "format", "enum"))
		}
		if tsToolWant(t, in, "properties", "schema", "type") != "object" {
			t.Fatalf("schema = %#v", tsToolWant(t, in, "properties", "schema"))
		}
	})
	// TS: packages/gateway/src/tool/browserbase-search.test.ts :: browserbaseSearch > creates a provider-executed Browserbase Search tool
	t.Run("search creates a provider-executed tool", func(t *testing.T) {
		tool := NewBrowserbaseSearch(BrowserbaseSearchConfig{NumResults: intPtr(5)}).ToTool()
		if tool.ProviderID != "gateway.browserbase_search" || !tool.ProviderExecuted || !reflect.DeepEqual(tool.ProviderArgs, map[string]interface{}{"numResults": 5}) {
			t.Fatalf("id=%q executed=%v args=%#v", tool.ProviderID, tool.ProviderExecuted, tool.ProviderArgs)
		}
	})
	// TS: packages/gateway/src/tool/browserbase-search.test.ts :: browserbaseSearch > describes the Browserbase Search API input constraints
	t.Run("search describes input constraints", func(t *testing.T) {
		in := tsToolJSON(t, NewBrowserbaseSearch(BrowserbaseSearchConfig{}).ToTool().Parameters)
		if !reflect.DeepEqual(in["required"], []interface{}{"query"}) {
			t.Fatalf("required = %#v", in["required"])
		}
		for path, want := range map[string]float64{"query/minLength": 1, "query/maxLength": 200, "num_results/minimum": 1, "num_results/maximum": 25} {
			parts := strings.Split(path, "/")
			if got := tsToolWant(t, in, "properties", parts[0], parts[1]); got != want {
				t.Fatalf("%s = %#v, want %v", path, got, want)
			}
		}
	})
}

func TestTSPortDeepSeekFetch(t *testing.T) {
	tool := NewDeepSeekFetch(DeepSeekFetchConfig{URL: "https://example.com"}).ToTool()
	plain := NewDeepSeekFetch(DeepSeekFetchConfig{}).ToTool()
	// TS: packages/gateway/src/tool/deepseek-fetch.test.ts :: deepseekFetch > registers a provider-executed tool with an optional pinned URL
	t.Run("registers a provider-executed tool", func(t *testing.T) {
		if tool.ProviderID != "gateway.deepseek_fetch" || !tool.ProviderExecuted || !reflect.DeepEqual(tool.ProviderArgs, map[string]interface{}{"url": "https://example.com"}) {
			t.Fatalf("id=%q executed=%v args=%#v", tool.ProviderID, tool.ProviderExecuted, tool.ProviderArgs)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-fetch.test.ts :: deepseekFetch > describes the required fetch URL
	t.Run("describes the required URL", func(t *testing.T) {
		in := tsToolJSON(t, plain.Parameters)
		if !reflect.DeepEqual(in["required"], []interface{}{"url"}) || tsToolWant(t, in, "properties", "url", "type") != "string" {
			t.Fatalf("schema = %#v", in)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-fetch.test.ts :: deepseekFetch > leaves URL validation to the gateway (%s)
	t.Run("leaves URL validation to the gateway", func(t *testing.T) {
		for _, u := range []string{"file:///etc/passwd", "https://user:password@example.com", "not a URL"} {
			raw, _ := json.Marshal(map[string]string{"url": u})
			tsToolOK(t, plain.Parameters, string(raw), true)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-fetch.test.ts :: deepseekFetch > accepts response %j
	t.Run("accepts responses", func(t *testing.T) {
		for _, v := range []string{`{"title":"","content":"# Markdown"}`, `{"content":"# Markdown"}`, `{"title":"Title","content":""}`, `{"error":"timeout","message":"Timed out"}`} {
			tsToolOK(t, plain.OutputSchema, v, true)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-fetch.test.ts :: deepseekFetch > rejects a response without content
	t.Run("rejects a response without content", func(t *testing.T) {
		tsToolOK(t, plain.OutputSchema, `{"title":"Title"}`, false)
	})
}

func TestTSPortDeepSeekSearch(t *testing.T) {
	plain := NewDeepSeekSearch(DeepSeekSearchConfig{}).ToTool()
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > registers a provider-executed tool with camelCase developer configuration
	t.Run("registers with camelCase configuration", func(t *testing.T) {
		tool := NewDeepSeekSearch(DeepSeekSearchConfig{Count: intPtr(5), NeedContent: boolPtr(true), OriQuestion: strPtrTS("Question"), Localization: "8.8.8.8"}).ToTool()
		want := map[string]interface{}{"count": 5, "needContent": true, "oriQuestion": "Question", "localization": "8.8.8.8"}
		if tool.ProviderID != "gateway.deepseek_search" || !tool.ProviderExecuted || !reflect.DeepEqual(tool.ProviderArgs, want) {
			t.Fatalf("id=%q executed=%v args=%#v", tool.ProviderID, tool.ProviderExecuted, tool.ProviderArgs)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > exposes wire input names but keeps localization developer-only
	t.Run("wire input names, localization developer-only", func(t *testing.T) {
		in := tsToolJSON(t, plain.Parameters)
		if !reflect.DeepEqual(in["required"], []interface{}{"query"}) ||
			tsToolWant(t, in, "properties", "query", "type") != "string" ||
			tsToolWant(t, in, "properties", "count", "type") != "integer" ||
			tsToolWant(t, in, "properties", "need_content", "type") != "boolean" {
			t.Fatalf("schema = %#v", in)
		}
		if _, ok := in["properties"].(map[string]interface{})["localization"]; ok {
			t.Fatal("localization must not be in the input schema")
		}
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > leaves query validation to the gateway (%j)
	t.Run("leaves query validation to the gateway", func(t *testing.T) {
		for _, q := range []string{"", " ", strings.Repeat("x", 129), strings.Repeat("\U0001F600", 129)} {
			raw, _ := json.Marshal(map[string]string{"query": q})
			tsToolOK(t, plain.Parameters, string(raw), true)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > accepts nullable result metadata and preserves additive response fields
	t.Run("nullable metadata and additive fields", func(t *testing.T) {
		// Validation only; the TS `result.value toEqual value` assertion is not made (the Go validator returns no parsed value).
		tsToolOK(t, plain.OutputSchema, `{"results":[{"authority":-1,"content":"","date":null,"rerank_score":2.4,"site_icon":null,"site_name":null,"snippet":"Snippet","summary":"Summary","title":"Title","url":"https://example.com","extra":true}]}`, true)
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > accepts result %j
	t.Run("accepts results", func(t *testing.T) {
		tsToolOK(t, plain.OutputSchema, `{"results":[]}`, true)
		tsToolOK(t, plain.OutputSchema, `{"error":"gateway_rate_limit","message":"Retry later","statusCode":429,"retryAfter":"2"}`, true)
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > accepts partial and evolving result metadata (%j)
	t.Run("partial and evolving metadata", func(t *testing.T) {
		for _, item := range []string{`{}`, `{"url":"https://example.com"}`, `{"authority":null,"summary":null,"future_field":true}`} {
			tsToolOK(t, plain.OutputSchema, `{"results":[`+item+`]}`, true)
		}
	})
	// TS: packages/gateway/src/tool/deepseek-search.test.ts :: deepseekSearch > rejects malformed result bodies
	t.Run("rejects malformed result bodies", func(t *testing.T) {
		tsToolOK(t, plain.OutputSchema, `{"results":null}`, false)
	})
}

func strPtrTS(s string) *string { return &s }

const tsTakoVariableCost = `{
  "request_id":"req_123",
  "cards":[
    {"card_id":"card_traffic","title":"vercel.com Traffic Summary","description":"Monthly visits to vercel.com","relevance":"High","relevance_score":4.2,"source_indexes":["data"],
     "content":{"content_format":"json_records","records":[{"month":"2026-09","visits":1000}],"total_rows":1,"truncated":false,"premium_rows":{"company_record":1},"redacted_cells":{"email":[0]},"total_matching":12,
       "export_pricing":{"baseline_usd":0.01,"max_rows_ceiling":1000,"row_cpm_usd":7,"premium_row_cpm_usd":{"company_record":20},"variable_cost_max_usd":0.05 %s}}},
    {"card_id":"card_over_cap","title":"vercel.com Backlinks","description":"Withheld","placeholder":{"withheld_source":"Semrush","reason":"over_cap" %s}},
    {"card_id":"card_not_served","title":"vercel.com Keywords","placeholder":{"withheld_source":"Semrush"}}
  ],
  "usage":{"total_cost_usd":0.08,"compute":{"cost_usd":0.01},"data":{"cost_usd":0.02,"datasets":1,"data_points":2 %s},"variable_cost":{"cost_usd":0.05 %s} %s}
}`

func tsTakoFill(pricing, placeholder, dataUsage, varUsage, usage string) string {
	parts := strings.Split(tsTakoVariableCost, "%s")
	vals := []string{pricing, placeholder, dataUsage, varUsage, usage}
	var b strings.Builder
	for i, p := range parts {
		b.WriteString(p)
		if i < len(vals) {
			b.WriteString(vals[i])
		}
	}
	return b.String()
}

func TestTSPortTakoSearch(t *testing.T) {
	tool := NewTakoSearch(TakoSearchConfig{}).ToTool()
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > passes developer-only configuration through as camelCase args
	t.Run("developer-only configuration as camelCase args", func(t *testing.T) {
		extra := map[string]interface{}{"output_settings": map[string]interface{}{"flat_results": map[string]interface{}{"max_results": 3}}}
		cfg := NewTakoSearch(TakoSearchConfig{VariableCost: boolPtr(false), NoMaxVariableCost: true, ExtraBody: extra}).ToTool()
		want := map[string]interface{}{"variableCost": false, "maxVariableCostUsd": nil, "extraBody": extra}
		if cfg.ProviderID != "gateway.tako_search" || !cfg.ProviderExecuted || !reflect.DeepEqual(cfg.ProviderArgs, want) {
			t.Fatalf("id=%q executed=%v args=%#v", cfg.ProviderID, cfg.ProviderExecuted, cfg.ProviderArgs)
		}
		if v, ok := cfg.ProviderArgs["maxVariableCostUsd"]; !ok || v != nil {
			t.Fatalf("maxVariableCostUsd = %#v present=%v, want present null", v, ok)
		}
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > keeps developer-only fields out of the input schema
	t.Run("developer-only fields stay out of the input schema", func(t *testing.T) {
		raw, _ := json.Marshal(tool.Parameters)
		for _, f := range []string{"variable_cost", "max_variable_cost_usd", "extra_body", "variableCost", "maxVariableCostUsd", "extraBody"} {
			if strings.Contains(string(raw), f) {
				t.Fatalf("input schema contains %q", f)
			}
		}
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > describes data surcharge controls in the input schema
	t.Run("data surcharge controls described", func(t *testing.T) {
		in := tsToolJSON(t, tool.Parameters)
		for path, sub := range map[string]string{"count": "data surcharge", "include_contents": "cards.content.export_pricing", "max_rows": "per 1,000 exported rows"} {
			d, _ := tsToolWant(t, in, "properties", "sources", "properties", "data", "properties", path, "description").(string)
			if !strings.Contains(d, sub) {
				t.Fatalf("%s description = %q, want it to contain %q", path, d, sub)
			}
		}
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > accepts a variable-cost response with placeholder cards
	t.Run("variable-cost response with placeholder cards", func(t *testing.T) {
		tsToolOK(t, tool.OutputSchema, tsTakoFill("", "", "", "", ""), true)
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > preserves additive fields on usage, pricing and placeholders
	t.Run("additive fields accepted", func(t *testing.T) {
		// Validation only; the TS `result.value toEqual value` preservation assertion is not made.
		tsToolOK(t, tool.OutputSchema, tsTakoFill(`,"future_field":4`, `,"future_field":5`, `,"future_field":2`, `,"future_field":3`, `,"future_field":1`), true)
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > still accepts and preserves the deprecated free_rows field
	t.Run("deprecated free_rows accepted", func(t *testing.T) {
		tsToolOK(t, tool.OutputSchema, tsTakoFill(`,"free_rows":0`, "", "", "", ""), true)
	})
	// TS: packages/gateway/src/tool/tako-search.test.ts :: takoSearch > declares relevance_score but not citation_number in the output schema
	t.Run("relevance_score declared, citation_number not", func(t *testing.T) {
		raw, _ := json.Marshal(tool.OutputSchema)
		if !strings.Contains(string(raw), "relevance_score") || strings.Contains(string(raw), "citation_number") {
			t.Fatalf("output schema relevance_score=%v citation_number=%v", strings.Contains(string(raw), "relevance_score"), strings.Contains(string(raw), "citation_number"))
		}
	})
}

func TestTSPortParallelSearchTS(t *testing.T) {
	tool := NewParallelSearch(ParallelSearchConfig{}).ToTool()
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > creates a provider-executed Parallel Search tool
	t.Run("creates a provider-executed tool", func(t *testing.T) {
		cfg := NewParallelSearch(ParallelSearchConfig{Mode: ParallelSearchModeFast, Location: "us", MaxCharsTotal: intPtr(8000),
			FetchPolicy: &ParallelSearchFetchPolicy{TimeoutSeconds: intPtr(10), DisableCacheFallback: boolPtr(true)}}).ToTool()
		want := map[string]interface{}{"mode": "fast", "location": "us", "maxCharsTotal": 8000,
			"fetchPolicy": map[string]interface{}{"timeoutSeconds": 10, "disableCacheFallback": true}}
		if cfg.ProviderID != "gateway.parallel_search" || !cfg.ProviderExecuted || !reflect.DeepEqual(cfg.ProviderArgs, want) {
			t.Fatalf("id=%q executed=%v args=%#v", cfg.ProviderID, cfg.ProviderExecuted, cfg.ProviderArgs)
		}
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > input schema > accepts mode %s
	t.Run("accepts every mode", func(t *testing.T) {
		for _, m := range []string{"turbo", "fast", "basic", "advanced", "one-shot", "agentic"} {
			tsToolOK(t, tool.Parameters, `{"objective":"Find the latest TypeScript release","mode":"`+m+`"}`, true)
		}
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > input schema > rejects an unknown mode
	t.Run("rejects an unknown mode", func(t *testing.T) {
		tsToolOK(t, tool.Parameters, `{"objective":"Find the latest TypeScript release","mode":"deep"}`, false)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > input schema > keeps the GA input fields
	t.Run("keeps the GA input fields", func(t *testing.T) {
		// Validation only; the TS `result.value toEqual input` assertion is not made.
		tsToolOK(t, tool.Parameters, `{"objective":"Find the Python 3 asyncio docs","search_queries":["python asyncio docs"],"location":"us","max_chars_total":6000,"fetch_policy":{"max_age_seconds":600,"timeout_seconds":10,"disable_cache_fallback":true},"source_policy":{"include_domains":["docs.python.org/3"]}}`, true)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > input schema > describes modes and domain/path prefixes in the JSON schema
	t.Run("describes modes and prefixes", func(t *testing.T) {
		in := tsToolJSON(t, tool.Parameters)
		if !reflect.DeepEqual(in["required"], []interface{}{"objective"}) ||
			!reflect.DeepEqual(tsToolWant(t, in, "properties", "mode", "enum"), []interface{}{"turbo", "fast", "basic", "advanced", "one-shot", "agentic"}) {
			t.Fatalf("schema = %#v", in)
		}
		d, _ := tsToolWant(t, in, "properties", "source_policy", "properties", "include_domains", "description").(string)
		if !strings.Contains(d, "domain/path") {
			t.Fatalf("include_domains description = %q", d)
		}
	})
	out := func(t *testing.T, v string, want bool) { t.Helper(); tsToolOK(t, tool.OutputSchema, v, want) }
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > validates a Beta response
	t.Run("output Beta response", func(t *testing.T) {
		out(t, `{"search_id":"search_beta_1","results":[{"url":"https://example.com/docs","title":"Example Docs","excerpts":["# Example Docs\nGetting started."]}],"usage":[{"name":"sku_search","count":1}]}`, true)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > validates a GA response with null fields
	t.Run("output GA with null fields", func(t *testing.T) {
		out(t, `{"search_id":"search_ga_1","results":[{"url":"https://example.com/docs","title":null,"publish_date":null,"excerpts":["First excerpt","Second excerpt"]},{"url":"https://example.com/blog","title":"Example Blog","publish_date":"2026-01-15","excerpts":[]}],"warnings":null,"usage":[{"name":"sku_search","count":1}],"session_id":"session_ga_1","metadata":null}`, true)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > validates a GA response with warnings
	t.Run("output GA with warnings", func(t *testing.T) {
		out(t, `{"search_id":"search_ga_2","results":[],"warnings":[{"type":"input_validation_warning","message":"Invalid location was ignored.","detail":{"field":"location"}}],"session_id":"session_ga_2"}`, true)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > validates a gateway error ($error)
	t.Run("output gateway errors", func(t *testing.T) {
		for _, v := range []string{`{"error":"execution_error","message":"Search failed"}`, `{"error":"timeout","message":"Search timed out","statusCode":504}`, `{"error":"gateway_rate_limit","message":"Too many requests"}`} {
			out(t, v, true)
		}
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > rejects a response without search_id
	t.Run("output rejects missing search_id", func(t *testing.T) {
		out(t, `{"results":[{"url":"https://example.com","excerpts":["Excerpt"]}]}`, false)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > rejects the previously declared camelCase shape
	t.Run("output rejects the camelCase shape", func(t *testing.T) {
		out(t, `{"searchId":"search_old_1","results":[{"url":"https://example.com","title":"Example","excerpt":"Excerpt"}]}`, false)
	})
	// TS: packages/gateway/src/tool/parallel-search.test.ts :: parallelSearch > output schema > does not declare fields the gateway never returns
	t.Run("output does not declare absent fields", func(t *testing.T) {
		raw, _ := json.Marshal(tool.OutputSchema)
		for _, f := range []string{"relevanceScore", "searchId", "publishDate", `"excerpt"`} {
			if strings.Contains(string(raw), f) {
				t.Fatalf("output schema contains %s", f)
			}
		}
	})
}
