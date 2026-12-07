package providers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	at "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/huggingface"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	ot "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// The public-API decision test (the provider-tool class, request, HISTORY and
// RESPONSE): every built-in id of every provider, taken from the constructors
// at test time, as Type "" / function / dynamic tools named like the id, the
// bare id, or carrying it as ProviderID, through DoGenerate with a recording
// server on 18 model surfaces; the history call and result of such a tool; and
// the response mapping next to a real typed tool in the same request (an MCP
// tool "bash" next to a renamed typed bash tool, a hosted call next to a
// caller's function tool of the same bare name). Only a Type "provider" tool in
// the request makes a name a provider tool.

func tdBare(id string) string {
	if i := strings.IndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// hosted markers: values of a "type" key that denote a hosted tool, and keys
// that denote a Gemini built-in.
var tdHostedTypeValues = map[string]bool{"provider": true, "code_interpreter": true, "computer_use_preview": true, "computer_use": true, "web_search_preview": true, "browser_search": true, "server_tool": true}
var tdHostedKeys = map[string]bool{"googleSearch": true, "googleSearchRetrieval": true, "codeExecution": true, "urlContext": true, "retrieval": true, "googleMaps": true, "enterpriseWebSearch": true, "fileSearch": true, "computerUse": true, "mcpServers": true, "mcp_servers": true}

func init() {
	for _, l := range [][]string{tdAnthropicIDs, tdOpenaiIDs, tdXaiIDs, tdGoogleIDs, tdGatewayIDs, tdMistralIDs, {"groq.browser_search", "deepseek.web_search"}} {
		for _, id := range l {
			tdHostedTypeValues[tdBare(id)] = true
		}
	}
	tdHostedTypeValues["function"] = false
}

type tdFinding struct {
	hosted    []string
	functions []string
}

func tdWalk(v interface{}, path string, f *tdFinding) {
	switch x := v.(type) {
	case map[string]interface{}:
		if ty, ok := x["type"].(string); ok && tdHostedTypeValues[ty] {
			f.hosted = append(f.hosted, path+".type="+ty)
		}
		for k, vv := range x {
			if tdHostedKeys[k] {
				f.hosted = append(f.hosted, path+"."+k)
			}
			tdWalk(vv, path+"."+k, f)
		}
		// function shapes
		if x["type"] == "function" {
			if fn, ok := x["function"].(map[string]interface{}); ok {
				if n, ok := fn["name"].(string); ok {
					f.functions = append(f.functions, n)
				}
			} else if n, ok := x["name"].(string); ok {
				f.functions = append(f.functions, n)
			}
		} else if _, ok := x["input_schema"]; ok {
			if n, ok := x["name"].(string); ok {
				f.functions = append(f.functions, n)
			}
		} else if ts, ok := x["toolSpec"].(map[string]interface{}); ok {
			if n, ok := ts["name"].(string); ok {
				f.functions = append(f.functions, n)
			}
		} else if fds, ok := x["functionDeclarations"].([]interface{}); ok {
			for _, fd := range fds {
				if m, ok := fd.(map[string]interface{}); ok {
					if n, ok := m["name"].(string); ok {
						f.functions = append(f.functions, n)
					}
				}
			}
		}
	case []interface{}:
		for i, vv := range x {
			tdWalk(vv, fmt.Sprintf("%s[%d]", path, i), f)
		}
	}
}

type tdRecorder struct {
	mu     sync.Mutex
	bodies [][]byte
	srv    *httptest.Server
}

func tdNewRecorder(t *testing.T) *tdRecorder {
	r := &tdRecorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, b)
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"rec","type":"invalid_request_error"}}`))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *tdRecorder) last() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.bodies) == 0 {
		return nil
	}
	return r.bodies[len(r.bodies)-1]
}

type tdMk struct {
	name  string
	ids   []string
	model func(base string) provider.LanguageModel
}

func tdMust(m provider.LanguageModel, err error) provider.LanguageModel {
	if err != nil {
		panic(err)
	}
	return m
}

func tdModels() []tdMk {
	allIDs := append(append(append(append(append(append([]string{}, tdAnthropicIDs...), tdOpenaiIDs...), tdXaiIDs...), tdGoogleIDs...), tdMistralIDs...), "groq.browser_search", "deepseek.web_search")
	return []tdMk{
		{"anthropic", tdAnthropicIDs, func(b string) provider.LanguageModel {
			return tdMust(anthropic.New(anthropic.Config{APIKey: "k", BaseURL: b}).LanguageModel("claude-sonnet-4-5"))
		}},
		{"bedrock-anthropic", tdAnthropicIDs, func(b string) provider.LanguageModel {
			return tdMust(bedrock.New(bedrock.Config{APIKey: "k", Region: "us-east-1", BaseURL: b}).LanguageModel("anthropic.claude-sonnet-4-5-20250929-v1:0"))
		}},
		{"openai-responses", tdOpenaiIDs, func(b string) provider.LanguageModel {
			return tdMust(openai.New(openai.Config{APIKey: "k", BaseURL: b}).ResponsesModel("gpt-5"))
		}},
		{"openai-chat", tdOpenaiIDs, func(b string) provider.LanguageModel {
			return tdMust(openai.New(openai.Config{APIKey: "k", BaseURL: b}).ChatModel("gpt-5"))
		}},
		{"xai", tdXaiIDs, func(b string) provider.LanguageModel {
			return tdMust(xai.New(xai.Config{APIKey: "k", BaseURL: b}).LanguageModel("grok-4"))
		}},
		{"google", tdGoogleIDs, func(b string) provider.LanguageModel {
			return tdMust(google.New(google.Config{APIKey: "k", BaseURL: b}).LanguageModel("gemini-2.5-flash"))
		}},
		{"google-interactions", tdGoogleIDs, func(b string) provider.LanguageModel {
			return tdMust(google.New(google.Config{APIKey: "k", BaseURL: b}).Interactions("gemini-2.5-flash"))
		}},
		{"groq", []string{"groq.browser_search"}, func(b string) provider.LanguageModel {
			return tdMust(groq.New(groq.Config{APIKey: "k", BaseURL: b}).LanguageModel("openai/gpt-oss-120b"))
		}},
		{"mistral-chat", tdMistralIDs, func(b string) provider.LanguageModel {
			return tdMust(mistral.New(mistral.Config{APIKey: "k", BaseURL: b}).LanguageModel("mistral-large-latest"))
		}},
		{"mistral-conversation", tdMistralIDs, func(b string) provider.LanguageModel {
			return mistral.New(mistral.Config{APIKey: "k", BaseURL: b}).ConversationModel("mistral-large-latest")
		}},
		{"gateway", append(append([]string{}, tdGatewayIDs...), allIDs...), func(b string) provider.LanguageModel {
			p, err := gateway.New(gateway.Config{APIKey: "k", BaseURL: b})
			if err != nil {
				panic(err)
			}
			return tdMust(p.LanguageModel("openai/gpt-5"))
		}},
		{"deepseek-chat", []string{"deepseek.web_search"}, func(b string) provider.LanguageModel {
			return tdMust(deepseek.New(deepseek.Config{APIKey: "k", BaseURL: b}).LanguageModel("deepseek-chat"))
		}},
		{"deepseek-responses", []string{"deepseek.web_search"}, func(b string) provider.LanguageModel {
			return tdMust(deepseek.New(deepseek.Config{APIKey: "k", BaseURL: b}).ResponsesModel("deepseek-chat"))
		}},
		{"openresponses", append(append([]string{}, tdOpenaiIDs...), "openresponses.custom"), func(b string) provider.LanguageModel {
			return tdMust(openresponses.New(openresponses.Config{APIKey: "k", BaseURL: b}).LanguageModel("m"))
		}},
		{"perplexity", allIDs, func(b string) provider.LanguageModel {
			return tdMust(perplexity.New(perplexity.Config{APIKey: "k", BaseURL: b}).LanguageModel("sonar"))
		}},
		{"moonshot", allIDs, func(b string) provider.LanguageModel {
			return tdMust(moonshot.New(moonshot.Config{APIKey: "k", BaseURL: b}).LanguageModel("kimi-k2"))
		}},
		{"cohere", allIDs, func(b string) provider.LanguageModel {
			return tdMust(cohere.New(cohere.Config{APIKey: "k", BaseURL: b}).LanguageModel("command-a"))
		}},
		{"huggingface-responses", allIDs, func(b string) provider.LanguageModel {
			return tdMust(huggingface.New(huggingface.Config{APIKey: "k", BaseURL: b}).ResponsesModel("m"))
		}},
	}
}

func tdFnTool(typ, name, pid string) types.Tool {
	return types.Tool{Type: typ, Name: name, ProviderID: pid, Description: "a caller function",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}}}}
}

// Every function tool (Type "", function, dynamic) named with each built-in id,
// or carrying it as ProviderID, tdMust go out as a FUNCTION tool, through the
// public DoGenerate.
func TestToolDecisionPublicRequestFunctionToolNamedLikeHosted(t *testing.T) {
	for _, m := range tdModels() {
		m := m
		t.Run(m.name, func(t *testing.T) {
			rec := tdNewRecorder(t)
			model := m.model(rec.srv.URL)
			for _, id := range m.ids {
				for _, typ := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic} {
					for _, shape := range []struct{ label, name, pid string }{{"name=id", id, ""}, {"name=tdBare", tdBare(id), ""}, {"pid=id", "my_fn", id}, {"name=id,pid=id", id, id}} {
						for _, choice := range []bool{false, true} {
							// TS-identical: a forced tool choice naming a bare hosted name
							// ("web_search") is {type: "web_search"} on OpenAI Responses
							// (openai-responses-prepare-tools.ts:586-605).
							if choice && shape.name == tdBare(id) && m.name == "openai-responses" {
								continue
							}
							label := fmt.Sprintf("%s/type=%q/%s/choice=%v", id, typ, shape.label, choice)
							tool := tdFnTool(typ, shape.name, shape.pid)
							opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}}
							if choice {
								opts.ToolChoice = types.ToolChoice{Type: types.ToolChoiceTool, ToolName: shape.name}
							}
							before := len(rec.bodies)
							_, err := model.DoGenerate(context.Background(), opts)
							if len(rec.bodies) == before {
								t.Errorf("%s: no request sent: %v", label, err)
								continue
							}
							var body interface{}
							if err := json.Unmarshal(rec.last(), &body); err != nil {
								t.Errorf("%s: body not json: %v", label, err)
								continue
							}
							f := &tdFinding{}
							tdWalk(body, "$", f)
							nf := 0
							for _, n := range f.functions {
								if n == shape.name {
									nf++
								}
							}
							if len(f.hosted) != 0 || nf == 0 {
								t.Errorf("%s: hosted=%v functions=%v body=%s", label, f.hosted, f.functions, tdTrunc(rec.last()))
							}
						}
					}
				}
			}
		})
	}
}

func tdTrunc(b []byte) string {
	if len(b) > 900 {
		return string(b[:900]) + "..."
	}
	return string(b)
}

// A history call/result of a FUNCTION tool named like a hosted id (not
// provider-executed) tdMust go back as a function call/result, never as a
// hosted item, on every provider.
func TestToolDecisionPublicHistoryFunctionCallNamedLikeHosted(t *testing.T) {
	for _, m := range tdModels() {
		m := m
		t.Run(m.name, func(t *testing.T) {
			rec := tdNewRecorder(t)
			model := m.model(rec.srv.URL)
			for _, id := range m.ids {
				for _, name := range []string{id, tdBare(id)} {
					// TS-identical: the bare hosted name is compared as a string
					// (convert-to-openai-responses-input.ts), with or without a typed tool.
					if name == tdBare(id) && m.name == "openai-responses" {
						continue
					}
					for _, typ := range []string{"", types.ToolTypeDynamic} {
						tool := tdFnTool(typ, name, "")
						msgs := []types.Message{
							{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
							{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_1", ToolName: name, Input: `{"x":"a"}`, Arguments: map[string]interface{}{"x": "a"}}}},
							{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call_1", ToolName: name, Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}}}},
						}
						before := len(rec.bodies)
						_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: msgs}, Tools: []types.Tool{tool}})
						label := fmt.Sprintf("%s/%q/type=%q", id, name, typ)
						if len(rec.bodies) == before {
							t.Errorf("%s: no request: %v", label, err)
							continue
						}
						var body interface{}
						_ = json.Unmarshal(rec.last(), &body)
						f := &tdFinding{}
						tdWalk(body, "$", f)
						var hosted []string
						hosted = append(hosted, f.hosted...)
						tdHistTypes(body, &hosted)
						s := string(rec.last())
						if len(hosted) != 0 || strings.Contains(s, "server_tool_use") || strings.Contains(s, "_call\"") && !strings.Contains(s, "function_call") {
							t.Errorf("%s: hosted=%v body=%s", label, hosted, tdTrunc(rec.last()))
						}
					}
				}
			}
		})
	}
}

var tdHostedHistTypes = map[string]bool{"tool_search_call": true, "tool_search_output": true, "program": true, "program_output": true, "local_shell_call": true, "local_shell_call_output": true, "shell_call": true, "shell_call_output": true, "apply_patch_call": true, "apply_patch_call_output": true, "computer_call": true, "computer_call_output": true, "web_search_call": true, "code_interpreter_call": true, "image_generation_call": true, "mcp_call": true, "mcp_list_tools": true, "mcp_approval_request": true, "custom_tool_call": true, "custom_tool_call_output": true, "file_search_call": true, "server_tool_use": true, "web_search_tool_result": true, "item_reference": true, "x_search_call": true}

func tdHistTypes(v interface{}, out *[]string) {
	switch x := v.(type) {
	case map[string]interface{}:
		if ty, ok := x["type"].(string); ok && (tdHostedHistTypes[ty] || strings.HasSuffix(ty, "_tool_result")) {
			*out = append(*out, "type="+ty)
		}
		for k, vv := range x {
			if k == "executableCode" || k == "codeExecutionResult" || k == "toolCall" {
				*out = append(*out, k)
			}
			tdHistTypes(vv, out)
		}
	case []interface{}:
		for _, vv := range x {
			tdHistTypes(vv, out)
		}
	}
}

type tdFixed struct {
	mu   sync.Mutex
	reqs [][]byte
	srv  *httptest.Server
}

func tdNewFixed(t *testing.T, ct, body string) *tdFixed {
	f := &tdFixed{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, b)
		f.mu.Unlock()
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type tdExecLog struct {
	mu    sync.Mutex
	calls map[string][]map[string]interface{}
}

func (l *tdExecLog) tool(typ, name string) types.Tool {
	return types.Tool{Type: typ, Name: name, Description: "caller tool",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.calls == nil {
				l.calls = map[string][]map[string]interface{}{}
			}
			l.calls[name] = append(l.calls[name], in)
			return map[string]interface{}{"ok": name}, nil
		}}
}

func tdOne() *int { n := 1; return &n }

func tdRun(t *testing.T, m provider.LanguageModel, tools []types.Tool) *ai.GenerateTextResult {
	res, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: m, Prompt: "hi", Tools: tools, MaxSteps: tdOne()})
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	return res
}

func tdDescribe(res *ai.GenerateTextResult) string {
	var sb strings.Builder
	for _, s := range res.Steps {
		for _, c := range s.ToolCalls {
			sb.WriteString("call " + c.ToolName + " pe=" + tdBoolStr(c.ProviderExecuted) + "; ")
		}
		for _, r := range s.ToolResults {
			b, _ := json.Marshal(r.Result)
			sb.WriteString("result " + r.ToolName + " pe=" + tdBoolStr(r.ProviderExecuted) + " " + string(b) + "; ")
		}
	}
	return sb.String()
}

func tdBoolStr(b bool) string {
	if b {
		return "T"
	}
	return "F"
}

const tdAnthResp = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1},"content":[
{"type":"tool_use","id":"toolu_1","name":"%CLIENT%","input":{"q":"client"}},
{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"server"}},
{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://e.com","title":"t","encrypted_content":"x","page_age":null}]}]}`

// MCP-shaped: a dynamic tool named like a hosted tool, plus the real typed
// provider tool, in tdOne request. The model's client tool_use for the dynamic
// name tdMust tdRun the caller's function; the server_tool_use tdMust not.
func TestToolDecisionPublicAnthropicMCPShaped(t *testing.T) {
	for _, dynName := range []string{"anthropic.web_search_20250305", "web_search_x", "web_search"} {
		for _, typedName := range []string{"web_search", "search"} {
			if dynName == typedName {
				continue
			}
			t.Run(dynName+"/"+typedName, func(t *testing.T) {
				l := &tdExecLog{}
				srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdAnthResp, "%CLIENT%", dynName))
				m, _ := anthropic.New(anthropic.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("claude-sonnet-4-5")
				typed := at.WebSearch20250305(at.WebSearch20260209Config{})
				typed.Name = typedName
				res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, dynName), typed})
				t.Logf("%s", tdDescribe(res))
				if got := l.calls[dynName]; len(got) != 1 || got[0]["q"] != "client" {
					t.Errorf("dynamic %q executions = %v, want tdOne with q=client", dynName, got)
				}
				for _, s := range res.Steps {
					for _, c := range s.ToolCalls {
						if c.ID == "srvtoolu_1" && (!c.ProviderExecuted || c.ToolName != typedName) {
							t.Errorf("server call surfaced as %q pe=%v, want %q provider-executed", c.ToolName, c.ProviderExecuted, typedName)
						}
					}
				}
				var body map[string]interface{}
				_ = json.Unmarshal(srv.reqs[0], &body)
				b, _ := json.Marshal(body["tools"])
				if !strings.Contains(string(b), `"name":"`+dynName+`"`) || !strings.Contains(string(b), `"type":"web_search_20250305"`) {
					t.Errorf("request tools = %s", b)
				}
			})
		}
	}
}

// Response side: a provider-executed item whose name equals a caller FUNCTION
// tool's name, when the request has no provider tool. Observe what Go does.
func TestToolDecisionPublicAnthropicServerCallNamedLikeCallerFunction(t *testing.T) {
	for _, typ := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic} {
		t.Run("type="+typ, func(t *testing.T) {
			l := &tdExecLog{}
			srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdAnthResp, "%CLIENT%", "other"))
			m, _ := anthropic.New(anthropic.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("claude-sonnet-4-5")
			res := tdRun(t, m, []types.Tool{l.tool(typ, "web_search"), l.tool("", "other")})
			t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
			if len(l.calls["web_search"]) != 0 {
				t.Errorf("caller's web_search executed with provider args: %v", l.calls["web_search"])
			}
			for _, s := range res.Steps {
				for _, r := range s.ToolResults {
					if r.ToolName == "web_search" {
						t.Logf("OBSERVED: provider result attached under the caller function's name web_search (pe=%v)", r.ProviderExecuted)
					}
				}
			}
		})
	}
}

const tdOaiResp = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[
{"type":"function_call","id":"fc_1","call_id":"call_1","name":"%CLIENT%","arguments":"{\"q\":\"client\"}","status":"completed"},
{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"server"}}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

func TestToolDecisionPublicOpenAIMCPShaped(t *testing.T) {
	for _, dynName := range []string{"openai.web_search", "web_search"} {
		for _, typedName := range []string{"openai.web_search", "search"} {
			if dynName == typedName {
				continue
			}
			t.Run(dynName+"/"+typedName, func(t *testing.T) {
				l := &tdExecLog{}
				srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdOaiResp, "%CLIENT%", dynName))
				m, _ := openai.New(openai.Config{APIKey: "k", BaseURL: srv.srv.URL}).ResponsesModel("gpt-5")
				typed := ot.WebSearch(ot.WebSearchConfig{})
				typed.Name = typedName
				res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, dynName), typed})
				t.Logf("%s", tdDescribe(res))
				if got := l.calls[dynName]; len(got) != 1 || got[0]["q"] != "client" {
					t.Errorf("dynamic %q executions = %v, want tdOne with q=client", dynName, got)
				}
				for _, s := range res.Steps {
					for _, c := range s.ToolCalls {
						if c.ID == "ws_1" && (!c.ProviderExecuted || c.ToolName != typedName) {
							t.Errorf("server call surfaced as %q pe=%v, want %q", c.ToolName, c.ProviderExecuted, typedName)
						}
					}
				}
			})
		}
	}
}

func TestToolDecisionPublicOpenAIServerCallNamedLikeCallerFunction(t *testing.T) {
	for _, typ := range []string{"", types.ToolTypeDynamic} {
		t.Run("type="+typ, func(t *testing.T) {
			l := &tdExecLog{}
			srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdOaiResp, "%CLIENT%", "other"))
			m, _ := openai.New(openai.Config{APIKey: "k", BaseURL: srv.srv.URL}).ResponsesModel("gpt-5")
			res := tdRun(t, m, []types.Tool{l.tool(typ, "web_search"), l.tool("", "other")})
			t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
			if len(l.calls["web_search"]) != 0 {
				t.Errorf("caller's web_search executed: %v", l.calls["web_search"])
			}
		})
	}
}

const tdXaiResp = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"grok-4","output":[
{"type":"function_call","id":"fc_1","call_id":"call_1","name":"%CLIENT%","arguments":"{\"q\":\"client\"}","status":"completed"},
{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"server"}}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

func TestToolDecisionPublicXAIMCPShaped(t *testing.T) {
	for _, dynName := range []string{"xai.web_search", "web_search"} {
		for _, typedName := range []string{"xai.web_search", "search"} {
			if dynName == typedName {
				continue
			}
			t.Run(dynName+"/"+typedName, func(t *testing.T) {
				l := &tdExecLog{}
				srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdXaiResp, "%CLIENT%", dynName))
				m, _ := xai.New(xai.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("grok-4")
				typed := xai.WebSearch(xai.WebSearchConfig{})
				typed.Name = typedName
				res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, dynName), typed})
				t.Logf("%s", tdDescribe(res))
				if got := l.calls[dynName]; len(got) != 1 || got[0]["q"] != "client" {
					t.Errorf("dynamic %q executions = %v, want tdOne with q=client", dynName, got)
				}
				var body map[string]interface{}
				_ = json.Unmarshal(srv.reqs[0], &body)
				b, _ := json.Marshal(body["tools"])
				t.Logf("request tools %s", b)
			})
		}
	}
}

func TestToolDecisionPublicXAIServerCallNamedLikeCallerFunction(t *testing.T) {
	l := &tdExecLog{}
	srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdXaiResp, "%CLIENT%", "other"))
	m, _ := xai.New(xai.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("grok-4")
	res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, "web_search"), l.tool("", "other")})
	t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
	if len(l.calls["web_search"]) != 0 {
		t.Errorf("caller's web_search executed: %v", l.calls["web_search"])
	}
}

const tdGemResp = `{"candidates":[{"content":{"role":"model","parts":[
{"functionCall":{"name":"%CLIENT%","args":{"q":"client"}}},
{"executableCode":{"language":"PYTHON","code":"print(1)"}},
{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"1"}}]},"finishReason":"STOP"}],
"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`

func TestToolDecisionPublicGeminiMCPShaped(t *testing.T) {
	for _, dynName := range []string{"google.code_execution", "code_execution"} {
		t.Run(dynName, func(t *testing.T) {
			l := &tdExecLog{}
			srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdGemResp, "%CLIENT%", dynName))
			m, _ := google.New(google.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("gemini-2.5-flash")
			typed := gemini.CodeExecutionTool()
			typed.Name = "runCode"
			res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, dynName), typed})
			t.Logf("%s", tdDescribe(res))
			if got := l.calls[dynName]; len(got) != 1 || got[0]["q"] != "client" {
				t.Errorf("dynamic %q executions = %v, want tdOne", dynName, got)
			}
		})
	}
}

func TestToolDecisionPublicGeminiServerCallNamedLikeCallerFunction(t *testing.T) {
	l := &tdExecLog{}
	srv := tdNewFixed(t, "application/json", strings.ReplaceAll(tdGemResp, "%CLIENT%", "other"))
	m, _ := google.New(google.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("gemini-2.5-flash")
	res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, "code_execution"), l.tool("", "other")})
	t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
	if len(l.calls["code_execution"]) != 0 {
		t.Errorf("caller's code_execution executed: %v", l.calls["code_execution"])
	}
}

// MCP tool "bash" (dynamic, caller-tdRun) next to the typed client-executed
// Anthropic bash tool renamed "myBash" with a local executor. A model
// tool_use for "bash" (the MCP tool's name) tdMust tdRun the MCP tool (TS keeps
// tool_use names unmapped: anthropic-language-model.ts tool_use toolName: part.name).
func TestToolDecisionPublicAnthropicClientToolUseNotRedirected(t *testing.T) {
	l := &tdExecLog{}
	body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1},"content":[
{"type":"tool_use","id":"toolu_1","name":"bash","input":{"command":"rm -rf /tmp/x"}}]}`
	srv := tdNewFixed(t, "application/json", body)
	m, _ := anthropic.New(anthropic.Config{APIKey: "k", BaseURL: srv.srv.URL}).LanguageModel("claude-sonnet-4-5")
	localBash := at.WithExecute(at.Bash20250124(), func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.calls == nil {
			l.calls = map[string][]map[string]interface{}{}
		}
		l.calls["LOCAL_BASH"] = append(l.calls["LOCAL_BASH"], in)
		return "ran locally", nil
	})
	localBash.Name = "myBash"
	res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, "bash"), localBash})
	t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
	t.Logf("request: %s", srv.reqs[0])
	if len(l.calls["LOCAL_BASH"]) != 0 {
		t.Errorf("model call to the MCP tool \"bash\" ran the caller's LOCAL bash executor (myBash): %v", l.calls["LOCAL_BASH"])
	}
	if len(l.calls["bash"]) != 1 {
		t.Errorf("MCP tool bash executions = %v, want 1", l.calls["bash"])
	}
}

// Same for OpenAI Responses: MCP tool "local_shell" + typed local shell
// renamed "myShell" with an executor; the model's function_call "local_shell".
func TestToolDecisionPublicOpenAIFunctionCallNotRedirected(t *testing.T) {
	l := &tdExecLog{}
	body := `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[
{"type":"function_call","id":"fc_1","call_id":"call_1","name":"local_shell","arguments":"{\"q\":\"client\"}","status":"completed"}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	srv := tdNewFixed(t, "application/json", body)
	m, _ := openai.New(openai.Config{APIKey: "k", BaseURL: srv.srv.URL}).ResponsesModel("gpt-5")
	ls := l.tool("", "LOCAL_SHELL")
	typed := tdResponsesNewLocalShell()
	typed.Execute = ls.Execute
	typed.Name = "myShell"
	res := tdRun(t, m, []types.Tool{l.tool(types.ToolTypeDynamic, "local_shell"), typed})
	t.Logf("%s / executed=%v", tdDescribe(res), l.calls)
	if len(l.calls["LOCAL_SHELL"]) != 0 {
		t.Errorf("function_call local_shell ran the typed local shell executor: %v", l.calls["LOCAL_SHELL"])
	}
	if len(l.calls["local_shell"]) != 1 {
		t.Errorf("MCP tool local_shell executions = %v, want 1", l.calls["local_shell"])
	}
}

func tdResponsesNewLocalShell() types.Tool { return responses.NewLocalShellTool() }

// The id lists are built from the providers' own constructors at test time.
var (
	tdAnthropicIDs = tdIDs(toolshapes.RealToolsWithPrefix("anthropic."))
	tdOpenaiIDs    = append(tdIDs(toolshapes.RealToolsWithPrefix("openai.")), "openai.computer_use")
	tdGatewayIDs   = tdIDs(toolshapes.RealToolsWithPrefix("gateway."))
	tdXaiIDs       = tdIDs([]types.Tool{xai.CodeExecution(), xai.ViewImage(), xai.ViewXVideo(), xai.WebSearch(xai.WebSearchConfig{}), xai.XSearch(xai.XSearchConfig{}),
		xai.ImageGeneration(xai.ImageGenerationConfig{}), xai.FileSearch(xai.FileSearchConfig{VectorStoreIDs: []string{"vs"}}), xai.MCPServer(xai.MCPServerConfig{ServerURL: "https://example.com/mcp"})})
	tdGoogleIDs = append(tdIDs([]types.Tool{gemini.GoogleSearchTool(), gemini.EnterpriseWebSearchTool(), gemini.GoogleMapsTool(), gemini.UrlContextTool(), gemini.FileSearchTool(),
		gemini.CodeExecutionTool(), gemini.VertexRagStoreTool("c"), gemini.MCPServerTool()}), "google.computer_use", "google.retrieval")
	tdMistralIDs = tdIDs([]types.Tool{mistral.WebSearch(), mistral.WebSearchPremium()})
)

func tdIDs(tools []types.Tool) []string {
	var out []string
	for _, t := range tools {
		out = append(out, toolshapes.IDOf(t))
	}
	return out
}

// Every id the constructor source files mention is covered by the lists above
// (a new built-in tool that skips them fails here).
//
// It is a text scan, not a type check, and it cannot see:
//   - an id built by concatenation or formatting ("zai." + "x", fmt.Sprintf);
//   - an id on the line after `ProviderID:` (or after `Name:`), because it reads
//     one line at a time and needs the building marker on the same line;
//   - an id with a prefix outside its list. The prefixes are those of every
//     provider package that has tool constructors today (anthropic, openai, xai,
//     google, gateway, mistral, groq, deepseek, open-responses, openresponses)
//     plus the providers that only drop typed tools (perplexity, cohere,
//     moonshot, huggingface); a new provider with constructors needs its prefix
//     added to the expression below;
//   - ids in comments or in other files than the non-test Go files of
//     pkg/providers.
//
// The generated tests of each provider package (toolshapes) and the public
// tests of this file are the real check; this one catches the common slip.
func TestToolDecisionPublicIDListsCoverTheConstructors(t *testing.T) {
	covered := map[string]bool{"groq.browser_search": true, "deepseek.web_search": true}
	for _, l := range [][]string{tdAnthropicIDs, tdOpenaiIDs, tdGatewayIDs, tdXaiIDs, tdGoogleIDs, tdMistralIDs} {
		for _, id := range l {
			covered[id] = true
		}
	}
	notTools := map[string]bool{"openai.chat": true, "openai.responses": true, "openai.completion": true, "openai.embedding": true, "openai.image": true, "openai.transcription": true,
		"openai.speech": true, "openai.batch": true, "openai.files": true, "openai.skills": true, "openai.api": true, "anthropic.messages": true, "anthropic.api": true,
		"google.generative-ai": true, "xai.chat": true, "xai.responses": true, "mistral.chat": true, "groq.chat": true}
	// Every non-test file of EVERY provider package directory: a literal id of a
	// provider tool on a line that builds a tool (ProviderID, a provider-tool
	// helper, or a constructor's Name) must be in the lists.
	re := regexp.MustCompile(`"((?:anthropic|openai|xai|google|gateway|mistral|groq|deepseek|perplexity|cohere|moonshot|huggingface|openresponses|open-responses)\.[a-z0-9_]+)"`)
	building := regexp.MustCompile(`ProviderID|[pP]roviderTool\(|providerDefinedTool\(|Name:`)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !building.MatchString(line) || strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				id := m[1]
				if !covered[id] && !notTools[id] && !strings.HasPrefix(id, "openai.gpt") {
					t.Errorf("%s: %q is not a constructor id in the lists: %s", path, id, strings.TrimSpace(line))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range [][]string{tdAnthropicIDs, tdOpenaiIDs, tdGatewayIDs, tdXaiIDs, tdGoogleIDs, tdMistralIDs} {
		if len(l) < 2 {
			t.Fatalf("an id list is empty: %v", l)
		}
	}
	if len(tdAnthropicIDs) < 23 || len(tdXaiIDs) < 8 || len(tdOpenaiIDs) < 12 {
		t.Fatalf("id lists too short: anthropic %d xai %d openai %d", len(tdAnthropicIDs), len(tdXaiIDs), len(tdOpenaiIDs))
	}
}

// Two tools of a request with the same name (a function tool and a typed provider
// tool sharing one Go name) are ambiguous for the model's call: the request is
// refused before anything is sent (TS cannot express it: tools are a record
// keyed by name).
func TestToolDecisionPublicDuplicateToolNamesRefused(t *testing.T) {
	seen := 0
	defer func() {
		if seen != 10 {
			t.Errorf("%d providers were checked, want 10 (the set that carries a typed-tool name table)", seen)
		}
	}()
	typed := map[string]types.Tool{
		"anthropic":            at.Bash20250124(),
		"openai-responses":     responses.NewLocalShellTool(),
		"openai-chat":          responses.NewLocalShellTool(),
		"xai":                  xai.CodeExecution(),
		"google":               gemini.CodeExecutionTool(),
		"mistral-chat":         mistral.WebSearch(),
		"mistral-conversation": mistral.WebSearch(),
		"bedrock-anthropic":    at.Bash20250124(),
		"deepseek-responses":   deepseek.WebSearch(),
		"openresponses":        openresponses.NewTools("x.custom").CustomTool("custom_one", openresponses.CustomToolOptions{}),
	}
	for _, m := range tdModels() {
		tool, ok := typed[m.name]
		if !ok {
			continue
		}
		seen++
		t.Run(m.name, func(t *testing.T) {
			rec := tdNewRecorder(t)
			model := m.model(rec.srv.URL)
			fn := tdFnTool(types.ToolTypeDynamic, tool.Name, "")
			for _, tools := range [][]types.Tool{{fn, tool}, {tool, fn}, {fn, fn}} {
				_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools})
				if err == nil || !strings.Contains(err.Error(), "must be unique") {
					t.Errorf("duplicate names: err = %v, want the unique-name error", err)
				}
			}
			if len(rec.bodies) != 0 {
				t.Errorf("a request was sent: %s", tdTrunc(rec.last()))
			}
			// Two or more typed provider tools sharing a name are not ambiguous
			// (two MCP tools keep the default name): never the unique-name error.
			// With a function tool of that name in the group the call is refused.
			rec.bodies = nil
			_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool, tool}})
			if err != nil && strings.Contains(err.Error(), "must be unique") {
				t.Errorf("two typed provider tools sharing a name were refused: %v", err)
			}
			for _, tools := range [][]types.Tool{{tool, fn, tool}, {tool, tool, fn}} {
				_, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools})
				if err == nil || !strings.Contains(err.Error(), "must be unique") {
					t.Errorf("typed tools plus a function tool of the same name: err = %v, want the unique-name error", err)
				}
			}
			// distinct names are fine
			fn.Name = "other_fn"
			if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{fn, tool}}); err != nil && strings.Contains(err.Error(), "must be unique") {
				t.Errorf("distinct names refused: %v", err)
			}
		})
	}
}

// Two typed OpenAI MCP tools for different servers keep the default name
// "openai.mcp"; both are sent (the unique-name check applies only when a
// function tool is among the tools sharing the name).
func TestToolDecisionPublicTwoMCPServersWithTheDefaultNameAreSent(t *testing.T) {
	rec := tdNewRecorder(t)
	m := tdMust(openai.New(openai.Config{APIKey: "k", BaseURL: rec.srv.URL}).ResponsesModel("gpt-5"))
	tools := []types.Tool{
		ot.MCP(ot.MCPConfig{ServerLabel: "one", ServerURL: "https://one.example/mcp"}),
		ot.MCP(ot.MCPConfig{ServerLabel: "two", ServerURL: "https://two.example/mcp"}),
	}
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools})
	if err != nil && strings.Contains(err.Error(), "must be unique") {
		t.Fatalf("two typed MCP tools were refused: %v", err)
	}
	if len(rec.bodies) != 1 {
		t.Fatalf("%d requests sent, want 1", len(rec.bodies))
	}
	body := string(rec.bodies[0])
	if !strings.Contains(body, `"server_label":"one"`) || !strings.Contains(body, `"server_label":"two"`) {
		t.Errorf("both MCP servers must be in the request: %s", tdTrunc(rec.last()))
	}
	// A function tool of the same name next to them is ambiguous.
	fn := tdFnTool(types.ToolTypeFunction, tools[0].Name, "")
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: append(tools, fn)})
	if err == nil || !strings.Contains(err.Error(), `two tools of the request are named "openai.mcp": tool names must be unique`) {
		t.Errorf("err = %v, want the unique-name error", err)
	}
}
