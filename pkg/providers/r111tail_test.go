package providers_test

// Round 111 (tail): a tool-call argument or tool-result output that cannot be
// encoded as JSON is an error naming the tool call, with zero requests, on
// every language model (before: the converters sent an empty string in its
// place). A NaN / Infinity is not one: it is null, as in JSON.stringify.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r111tailCycle() interface{} {
	m := map[string]interface{}{}
	m["self"] = m
	return m
}

type r111tailPos struct {
	name  string
	parts func(v interface{}) []types.Message
}

func r111tailPositions() []r111tailPos {
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
	call := func(args map[string]interface{}) types.Message {
		return types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: args}}}
	}
	result := func(res types.ToolResultContent) []types.Message {
		res.ToolCallID, res.ToolName = "c1", "t"
		return []types.Message{user, call(map[string]interface{}{}), {Role: types.RoleTool, Content: []types.ContentPart{res}}}
	}
	out := func(o types.ToolResultOutput) []types.Message { return result(types.ToolResultContent{Output: &o}) }
	return []r111tailPos{
		{"toolcall-arguments", func(v interface{}) []types.Message {
			return []types.Message{user, call(map[string]interface{}{"a": v})}
		}},
		{"toolcall-arguments-pointer-part", func(v interface{}) []types.Message {
			return []types.Message{user, {Role: types.RoleAssistant, Content: []types.ContentPart{&types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": v}}}}}
		}},
		{"toolcalls-field", func(v interface{}) []types.Message {
			return []types.Message{user, {Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": v}}}}}
		}},
		{"result-legacy", func(v interface{}) []types.Message { return result(types.ToolResultContent{Result: v}) }},
		{"result-legacy-member", func(v interface{}) []types.Message {
			return result(types.ToolResultContent{Result: map[string]interface{}{"a": v}})
		}},
		{"result-output-json", func(v interface{}) []types.Message {
			return out(types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"a": v}})
		}},
		{"result-output-text-nonstring", func(v interface{}) []types.Message {
			return out(types.ToolResultOutput{Type: types.ToolResultOutputText, Value: []interface{}{v}})
		}},
		{"result-output-error-json", func(v interface{}) []types.Message {
			return out(types.ToolResultOutput{Type: types.ToolResultOutputError, Value: map[string]interface{}{"a": v}})
		}},
		{"result-output-content-value", func(v interface{}) []types.Message {
			return out(types.ToolResultOutput{Type: types.ToolResultOutputContent, Value: []interface{}{v}})
		}},
		{"result-output-content-block", func(v interface{}) []types.Message {
			return out(types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{types.CustomContentBlock{ProviderOptions: map[string]interface{}{"x": v}}}})
		}},
	}
}

// r111tailCircularProviders are the language models whose TS converter is
// convertToOpenAICompatibleChatMessages (or OpenAI's chat converter), which
// encodes tool-call arguments and json, error-json and content outputs with
// stringifyWithBigIntAndCycles: a cycle there is sent as "[Circular]", not
// rejected (prompt.ToOpenAIMessagesOptions.StringifyBigIntAndCycles).
var r111tailCircularProviders = map[string]bool{
	"baseten": true, "deepinfra": true, "fireworks": true, "gmicloud": true, "ollama": true,
	"subquadratic": true, "tencent": true, "together": true, "vercel": true, "zai": true,
}

// r111tailCircularPositions are the tool values those converters stringify.
var r111tailCircularPositions = map[string]bool{
	"toolcall-arguments": true, "toolcall-arguments-pointer-part": true, "toolcalls-field": true,
	"result-legacy": true, "result-legacy-member": true, "result-output-json": true,
	"result-output-error-json": true, "result-output-content-value": true,
}

func TestR111tailUnencodableToolPartsAreAnErrorOnEveryLanguageModel(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	values := []struct {
		name string
		v    func() interface{}
	}{
		{"func", func() interface{} { return func() {} }},
		{"chan", func() interface{} { return make(chan int) }},
		{"cycle", r111tailCycle},
		{"panics", func() interface{} { return r111prov2Panics{} }},
		{"fails", func() interface{} { return r111prov2Fails{} }},
	}
	var mu sync.Mutex
	var failures []string
	cases := 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			key := cell.Kind + "/" + cell.Method
			if cell.Kind != "language" || seen[key] {
				continue
			}
			seen[key] = true
			for _, pos := range r111tailPositions() {
				for _, val := range values {
					c := r111prov2Call{messages: pos.parts(val.v())}
					c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
					o := r111prov2Run(dir, cell.Kind, cell.Method, &c)
					cases++
					bad := ""
					circular := val.name == "cycle" && r111tailCircularProviders[dir] && r111tailCircularPositions[pos.name]
					switch {
					case o.pnc != "" || o.hang != "":
						bad = "crash"
					case circular && (o.err != nil || o.reqs != 1 || !strings.Contains(o.bodies, `[Circular]`)):
						bad = fmt.Sprintf("want the cycle sent as [Circular] (err %v)", o.err)
					case circular:
					case o.err == nil || o.reqs != 0:
						bad = "want an error and zero requests"
					case !strings.Contains(o.err.Error(), `"c1"`) || !strings.Contains(o.err.Error(), "cannot be encoded as JSON"):
						bad = "error does not name the tool call: " + o.err.Error()
					}
					if bad != "" {
						mu.Lock()
						failures = append(failures, fmt.Sprintf("%s %s/%s %s %s: %s (requests %d)", dir, cell.Kind, cell.Method, pos.name, val.name, bad, o.reqs))
						mu.Unlock()
					}
				}
			}
		}
	}
	if cases < 1000 {
		t.Errorf("only %d cases ran: the sweep lost its providers", cases)
	}
	t.Logf("%d cases", cases)
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
}

// TestR111tailNonFiniteToolResultStaysNull: an ordinary accident, a NaN or
// Infinity inside a tool result or tool-call argument, is not an error. It is
// null on the wire, as JSON.stringify writes it.
func TestR111tailNonFiniteToolResultStaysNull(t *testing.T) {
	for _, dir := range []string{"openai", "anthropic", "google", "mistral"} {
		for _, pos := range r111tailPositions() {
			if pos.name != "toolcall-arguments" && pos.name != "result-legacy-member" {
				continue
			}
			for _, f := range []float64{math.NaN(), math.Inf(1)} {
				c := r111prov2Call{messages: pos.parts(f)}
				c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
				o := r111prov2Run(dir, "language", "generate", &c)
				if o.pnc != "" || o.reqs != 1 {
					t.Errorf("%s %s %v: panic %q, requests %d, err %v", dir, pos.name, f, o.pnc, o.reqs, o.err)
					continue
				}
				if !strings.Contains(o.bodies, "null") || strings.Contains(o.bodies, "NaN") {
					t.Errorf("%s %s %v: body lacks null: %s", dir, pos.name, f, o.bodies)
				}
			}
		}
	}
}
