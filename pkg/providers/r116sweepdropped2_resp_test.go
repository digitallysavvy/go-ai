package providers_test

// Round 116, sweep-dropped2, item 5: the response side. A response that is
// truncated or malformed must reach the caller as an error or as an explicit,
// documented fallback; it must never become a silently different value.
//
// Per wire family (OpenAI chat, OpenAI Responses, Anthropic Messages, Cohere
// v2) a fixture streams a tool call whose arguments are cut in the middle of
// an array, in three ways: the stream finishes normally after the cut, the
// stream ends with no finish at all, and the control with complete arguments.
// Every provider that decodes a fixture (a tool-call chunk comes out) is held
// to the same invariants:
//
//	I1  a tool-call chunk whose RawArguments is not valid JSON carries no
//	    parsed arguments (Arguments nil): nothing can execute it as {} or as a
//	    repaired prefix;
//	I2  a tool-call chunk with parsed arguments has valid RawArguments (or none)
//	    and the arguments are exactly what the raw text parses to;
//	I3  the truncated call is neither dropped without a trace (a tool-input
//	    start that never reaches a tool-call or an error chunk) nor reported
//	    with a finish reason that says the call completed cleanly without an
//	    error or an invalid marker;
//	I4  the control call decodes to the complete arguments.
//
// R116_RESP_TSV=<file> writes every (provider, family, case) row.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116respFixture struct {
	family, name string
	stream       bool
	body         string
	ctype        string
}

func r116sse(lines ...string) string {
	return strings.Join(lines, "\n\n") + "\n\n"
}

func r116js(v interface{}) string { b, _ := json.Marshal(v); return string(b) }

// r116respFixtures builds the fixtures. part1 + part2 are the argument text; a
// cut is a prefix of the complete text `{"city":"Paris","n":[1,2]}`.
func r116respFixtures() []r116respFixture {
	complete := []string{`{"city":"Par`, `is","n":[1,2]}`}
	cut := []string{`{"city":"Par`, `is","n":[1,2`}
	var out []r116respFixture
	for _, c := range []struct {
		name  string
		parts []string
		close bool // the stream finishes normally
	}{{"truncated-finished", cut, true}, {"truncated-eof", cut, false}, {"control", complete, true}} {
		// OpenAI chat
		chat := []string{
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"t","arguments":""}}]},"finish_reason":null}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + r116js(c.parts[0]) + `}}]},"finish_reason":null}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + r116js(c.parts[1]) + `}}]},"finish_reason":null}]}`,
		}
		if c.close {
			chat = append(chat,
				`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`,
				`data: [DONE]`)
		}
		out = append(out, r116respFixture{"openai-chat", c.name, true, r116sse(chat...), "text/event-stream"})

		// OpenAI Responses
		full := c.parts[0] + c.parts[1]
		resp := []string{
			`data: {"type":"response.created","response":{"id":"r1","created_at":1,"model":"m"}}`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"t","arguments":""}}`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":` + r116js(c.parts[0]) + `}`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":` + r116js(c.parts[1]) + `}`,
		}
		if c.close {
			resp = append(resp,
				`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"t","arguments":`+r116js(full)+`,"status":"completed"}}`,
				`data: {"type":"response.completed","response":{"id":"r1","created_at":1,"model":"m","incomplete_details":null,"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}}`)
		}
		out = append(out, r116respFixture{"openai-responses", c.name, true, r116sse(resp...), "text/event-stream"})

		// Anthropic Messages
		ant := []string{
			"event: message_start\n" + `data: {"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":3,"output_tokens":1}}}`,
			"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"t","input":{}}}`,
			"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + r116js(c.parts[0]) + `}}`,
			"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + r116js(c.parts[1]) + `}}`,
		}
		if c.close {
			ant = append(ant,
				"event: content_block_stop\n"+`data: {"type":"content_block_stop","index":0}`,
				"event: message_delta\n"+`data: {"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":4}}`,
				"event: message_stop\n"+`data: {"type":"message_stop"}`)
		}
		out = append(out, r116respFixture{"anthropic", c.name, true, r116sse(ant...), "text/event-stream"})

		// Cohere v2
		coh := []string{
			`data: {"type":"message-start","id":"m1","delta":{"message":{"role":"assistant","content":[],"tool_plan":"","tool_calls":[],"citations":[]}}}`,
			`data: {"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"call_1","type":"function","function":{"name":"t","arguments":""}}}}}`,
			`data: {"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":` + r116js(c.parts[0]) + `}}}}}`,
			`data: {"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":` + r116js(c.parts[1]) + `}}}}}`,
		}
		if c.close {
			coh = append(coh,
				`data: {"type":"tool-call-end","index":0}`,
				`data: {"type":"message-end","delta":{"finish_reason":"TOOL_CALL","usage":{"billed_units":{"input_tokens":3,"output_tokens":4},"tokens":{"input_tokens":3,"output_tokens":4}}}}`)
		}
		out = append(out, r116respFixture{"cohere", c.name, true, r116sse(coh...), "text/event-stream"})
	}
	// a chunk of the stream that is not JSON (cut off) in the middle of a
	// stream: the call must say so (an error chunk or an error), not skip it
	for _, f := range append([]r116respFixture{}, out...) {
		if !f.stream || f.name != "control" {
			continue
		}
		lines := strings.Split(strings.TrimSuffix(f.body, "\n\n"), "\n\n")
		if len(lines) < 4 {
			continue
		}
		i := 2 // the second argument delta
		last := lines[i][strings.LastIndex(lines[i], "data: "):]
		lines[i] = strings.Replace(lines[i], last, last[:len(last)/2], 1)
		out = append(out, r116respFixture{f.family, "corrupt-chunk", true, strings.Join(lines, "\n\n") + "\n\n", f.ctype})
	}
	// Gemini: the function call arrives whole; a cut chunk is the only failure
	gem := `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"t","args":{"city":"Paris","n":[1,2]}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`
	out = append(out,
		r116respFixture{"gemini", "control", true, "data: " + gem + "\n\n", "text/event-stream"},
		r116respFixture{"gemini", "corrupt-chunk", true, "data: " + gem[:len(gem)/2] + "\n\n" + "data: " + gem + "\n\n", "text/event-stream"},
		r116respFixture{"gemini", "truncated-eof", true, "data: " + gem[:len(gem)/2] + "\n\n", "text/event-stream"},
		r116respFixture{"gemini", "control", false, gem, "application/json"},
		r116respFixture{"gemini", "truncated", false, gem[:len(gem)/2], "application/json"},
	)
	// non-streaming: the arguments string is cut
	for _, c := range []struct{ name, args string }{{"truncated", `{"city":"Paris","n":[1,2`}, {"control", `{"city":"Paris","n":[1,2]}`}} {
		out = append(out,
			r116respFixture{"openai-chat", c.name, false, `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"t","arguments":` + r116js(c.args) + `}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`, "application/json"},
			r116respFixture{"openai-responses", c.name, false, `{"id":"r1","object":"response","created_at":1,"model":"m","status":"completed","output":[{"type":"function_call","id":"fc_1","call_id":"call_1","name":"t","arguments":` + r116js(c.args) + `,"status":"completed"}],"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}`, "application/json"},
			r116respFixture{"cohere", c.name, false, `{"id":"m1","finish_reason":"TOOL_CALL","message":{"role":"assistant","tool_plan":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"t","arguments":` + r116js(c.args) + `}}]},"usage":{"billed_units":{"input_tokens":3,"output_tokens":4},"tokens":{"input_tokens":3,"output_tokens":4}}}`, "application/json"},
		)
	}
	return out
}

type r116respOut struct {
	calls     []types.ToolCall
	inputs    int // tool-input-start chunks
	errChunks int
	finish    string
	err       error
	events    []string
}

func r116respCollect(rig *r116rig, fx r116respFixture) (o r116respOut) {
	m := r116model(rig.p, rig.dir, "language")
	lm, ok := m.(provider.LanguageModel)
	if !ok {
		o.err = fmt.Errorf("no language model")
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "weather?"}, Tools: []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}}}}}
	pnc, hang := confGuard("response", 8*time.Second, func() {
		if !fx.stream {
			res, err := lm.DoGenerate(ctx, opts)
			o.err = err
			if res != nil {
				o.calls = res.ToolCalls
				o.finish = string(res.FinishReason)
			}
			return
		}
		st, err := lm.DoStream(ctx, opts)
		if err != nil {
			o.err = err
			return
		}
		for i := 0; i < 400; i++ {
			ch, nerr := st.Next()
			if nerr != nil {
				if nerr != io.EOF {
					o.err = nerr
				}
				break
			}
			if ch == nil {
				break
			}
			o.events = append(o.events, string(ch.Type))
			switch ch.Type {
			case provider.ChunkTypeToolCall:
				if ch.ToolCall != nil {
					o.calls = append(o.calls, *ch.ToolCall)
				}
			case provider.ChunkTypeToolInputStart:
				o.inputs++
			case provider.ChunkTypeError:
				o.errChunks++
			case provider.ChunkTypeFinish:
				o.finish = string(ch.FinishReason)
			}
		}
		_ = st.Close()
	})
	if pnc != "" {
		o.err = fmt.Errorf("PANIC %s", pnc)
	}
	if hang != "" {
		o.err = fmt.Errorf("HANG %s", hang)
	}
	return o
}

func TestR116sweep2ResponseToolCalls(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	fixtures := r116respFixtures()
	only := os.Getenv("R116_DROPPED_ONLY")
	var rows, failures []string
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		if only != "" && !strings.Contains(","+only+",", ","+dir+",") {
			continue
		}
		var cur *r116respFixture
		reply := func(r *http.Request, body []byte) (int, string, string, bool) {
			if cur == nil {
				return 0, "", "", false
			}
			isStream := strings.Contains(string(body), `"stream":true`) || strings.Contains(r.URL.Path, "tream")
			if isStream != cur.stream {
				return 0, "", "", false
			}
			return 200, cur.ctype, cur.body, true
		}
		rig, err := r116newRigReply(dir, reply)
		if err != nil {
			continue
		}
		if r116model(rig.p, dir, "language") == nil {
			rig.stop()
			continue
		}
		for i := range fixtures {
			fx := fixtures[i]
			if fx.family == "gemini" && dir != "google" && dir != "googlevertex" {
				continue // only the Gemini providers speak this wire
			}
			cur = &fx
			o := r116respCollect(rig, fx)
			// a family the provider does not speak decodes to nothing
			decoded := len(o.calls) > 0 || o.inputs > 0 || (fx.family == "gemini" && (o.finish == "tool-calls" || o.finish == "stop"))
			status := "not-this-wire"
			if decoded {
				status = "ok"
			}
			var bad []string
			for _, c := range o.calls {
				rawValid := c.RawArguments != "" && json.Valid([]byte(c.RawArguments))
				if c.RawArguments != "" && !rawValid && c.Arguments != nil {
					bad = append(bad, fmt.Sprintf("I1: raw %q is not JSON but Arguments=%v", c.RawArguments, c.Arguments))
				}
				if rawValid && c.Arguments != nil {
					var want map[string]interface{}
					_ = json.Unmarshal([]byte(c.RawArguments), &want)
					if !reflect.DeepEqual(r116normJSON(want), r116normJSON(c.Arguments)) {
						bad = append(bad, fmt.Sprintf("I2: raw %q but Arguments=%v", c.RawArguments, c.Arguments))
					}
				}
				if fx.name == "truncated-finished" || fx.name == "truncated" {
					if c.RawArguments == "" && len(c.Arguments) > 0 {
						// arguments with no raw text: the provider repaired or invented them
						if v, ok := c.Arguments["n"].([]interface{}); ok && len(v) == 3 {
							bad = append(bad, fmt.Sprintf("I1: truncated call carries repaired arguments %v", c.Arguments))
						}
					}
				}
				if fx.name == "control" {
					if c.Arguments == nil || fmt.Sprint(c.Arguments["city"]) != "Paris" {
						bad = append(bad, fmt.Sprintf("I4: control call decodes to %v (raw %q)", c.Arguments, c.RawArguments))
					}
				}
			}
			// a call cut off with no finish is dropped, as long as the stream says so:
			// finish reason interrupted / error, an error chunk or an error
			if decoded && fx.name != "control" && fx.stream && len(o.calls) == 0 && o.errChunks == 0 && o.err == nil && o.finish != "interrupted" && o.finish != "error" {
				bad = append(bad, fmt.Sprintf("I3: tool-input started and the truncated call vanished with finish=%q and no tool-call, error chunk or error", o.finish))
			}
			if decoded && fx.name == "truncated-eof" && (o.finish == "tool-calls" || o.finish == "stop") {
				bad = append(bad, fmt.Sprintf("I3: the stream ended in the middle of a tool call and finished with %q", o.finish))
			}
			if decoded && fx.name == "control" && len(o.calls) == 0 {
				bad = append(bad, "I4: control stream produced no tool call")
			}
			// I5: a chunk that is not JSON must surface: an error chunk, an error,
			// or a finish reason that says the stream is not whole
			if decoded && fx.name == "corrupt-chunk" && o.errChunks == 0 && o.err == nil && o.finish != "error" && o.finish != "interrupted" {
				bad = append(bad, fmt.Sprintf("I5: a corrupt chunk in the middle of the stream was skipped silently (finish=%q, %d calls)", o.finish, len(o.calls)))
			}
			if fx.family == "gemini" && (fx.name == "truncated" || fx.name == "truncated-eof") && o.err == nil && o.errChunks == 0 && o.finish != "error" && o.finish != "interrupted" {
				bad = append(bad, fmt.Sprintf("I5: a truncated Gemini body was accepted (finish=%q, %d calls)", o.finish, len(o.calls)))
			}
			rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\tcalls=%d inputs=%d errs=%d err=%v finish=%s\t%s", dir, fx.family, fx.name, status, len(o.calls), o.inputs, o.errChunks, o.err != nil, o.finish, strings.Join(bad, "; ")))
			for _, b := range bad {
				failures = append(failures, fmt.Sprintf("%s %s %s: %s", dir, fx.family, fx.name, b))
			}
		}
		rig.stop()
	}
	sort.Strings(rows)
	if path := os.Getenv("R116_RESP_TSV"); path != "" {
		_ = os.WriteFile(path, []byte("provider\tfamily\tcase\tdecoded\tresult\tviolations\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
}

func r116normJSON(v interface{}) interface{} {
	b, _ := json.Marshal(v)
	var out interface{}
	_ = json.Unmarshal(b, &out)
	return out
}

// r116respMutations: non-streaming bodies with one field of the wrong type.
// TS parses every response with a zod schema (usage counts z.number(),
// finish_reason z.string(), tool-call arguments z.string(), ...), so a
// provider that decodes the control must fail the call on each of these.
func r116respMutations() []r116respFixture {
	var out []r116respFixture
	usage := `{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}`
	chat := func(msg, finish, usg string) string {
		return `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":` + msg + `,"finish_reason":` + finish + `}],"usage":` + usg + `}`
	}
	call := func(args string) string {
		return `{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"t","arguments":` + args + `}}]}`
	}
	good := r116js(`{"city":"Paris"}`)
	out = append(out,
		r116respFixture{"openai-chat", "control", false, chat(call(good), `"tool_calls"`, usage), "application/json"},
		r116respFixture{"openai-chat", "usage-string", false, chat(call(good), `"tool_calls"`, `{"prompt_tokens":"three","completion_tokens":4,"total_tokens":7}`), "application/json"},
		r116respFixture{"openai-chat", "finish-object", false, chat(call(good), `{"x":1}`, usage), "application/json"},
		r116respFixture{"openai-chat", "arguments-object", false, chat(call(`{"city":"Paris"}`), `"tool_calls"`, usage), "application/json"},
		r116respFixture{"openai-chat", "content-number", false, chat(`{"role":"assistant","content":7}`, `"stop"`, usage), "application/json"},
		r116respFixture{"openai-chat", "choices-empty", false, `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[],"usage":` + usage + `}`, "application/json"},
		r116respFixture{"openai-chat", "choices-missing", false, `{"id":"c1","object":"chat.completion","created":1,"model":"m","usage":` + usage + `}`, "application/json"},
		r116respFixture{"openai-chat", "name-missing", false, chat(`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"arguments":`+good+`}}]}`, `"tool_calls"`, usage), "application/json"},
	)
	resp := func(item, usg string) string {
		return `{"id":"r1","object":"response","created_at":1,"model":"m","status":"completed","output":[` + item + `],"usage":` + usg + `}`
	}
	fc := func(args string) string {
		return `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"t","arguments":` + args + `,"status":"completed"}`
	}
	rusage := `{"input_tokens":3,"output_tokens":4,"total_tokens":7}`
	out = append(out,
		r116respFixture{"openai-responses", "control", false, resp(fc(good), rusage), "application/json"},
		r116respFixture{"openai-responses", "usage-string", false, resp(fc(good), `{"input_tokens":"three","output_tokens":4,"total_tokens":7}`), "application/json"},
		r116respFixture{"openai-responses", "arguments-object", false, resp(fc(`{"city":"Paris"}`), rusage), "application/json"},
		r116respFixture{"openai-responses", "output-not-array", false, `{"id":"r1","object":"response","created_at":1,"model":"m","status":"completed","output":"x","usage":` + rusage + `}`, "application/json"},
	)
	return out
}

func TestR116sweep2ResponseWrongTypedFields(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	fixtures := r116respMutations()
	only := os.Getenv("R116_DROPPED_ONLY")
	// Default sample (this test took 60 s non-race, over 60 s under -race): each
	// response family is tried on the first provider that decodes its control
	// body. R116_RESP_FULL=1 (or R116_DROPPED_ONLY) runs every provider.
	full := os.Getenv("R116_RESP_FULL") != "" || only != ""
	familyOwner := map[string]string{}
	var rows, failures []string
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		if only != "" && !strings.Contains(","+only+",", ","+dir+",") {
			continue
		}
		var cur *r116respFixture
		reply := func(r *http.Request, body []byte) (int, string, string, bool) {
			if cur == nil || strings.Contains(string(body), `"stream":true`) {
				return 0, "", "", false
			}
			return 200, cur.ctype, cur.body, true
		}
		rig, err := r116newRigReply(dir, reply)
		if err != nil || r116model(rig.p, dir, "language") == nil {
			if rig != nil {
				rig.stop()
			}
			continue
		}
		decodes := map[string]bool{}
		for i := range fixtures {
			fx := fixtures[i]
			cur = &fx
			if owner, taken := familyOwner[fx.family]; !full && taken && owner != dir {
				continue // the family is sampled on its first provider
			}
			o := r116respCollect(rig, fx)
			if fx.name == "control" {
				decodes[fx.family] = len(o.calls) == 1 && o.err == nil
				if decodes[fx.family] && !full {
					if _, taken := familyOwner[fx.family]; !taken {
						familyOwner[fx.family] = dir
					}
				}
				continue
			}
			if !decodes[fx.family] || (!full && familyOwner[fx.family] != dir) {
				continue
			}
			verdict := "error"
			if o.err == nil {
				verdict = fmt.Sprintf("ACCEPTED calls=%d finish=%s", len(o.calls), o.finish)
				failures = append(failures, fmt.Sprintf("%s %s %s: the call succeeded (%s); TS rejects the response", dir, fx.family, fx.name, verdict))
			}
			rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s", dir, fx.family, fx.name, verdict))
		}
		rig.stop()
	}
	sort.Strings(rows)
	t.Logf("%d response cases tried over %d families", len(rows), len(familyOwner))
	if path := os.Getenv("R116_RESPTYPES_TSV"); path != "" {
		_ = os.WriteFile(path, []byte("provider\tfamily\tcase\tresult\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	sort.Strings(failures)
	for _, f := range failures {
		if why := r116respAccepted(f); why != "" {
			t.Logf("ALLOWED (%s): %s", why, f)
			continue
		}
		t.Error(f)
	}
}

// r116respAccepted: wrong-typed response fields a provider accepts on purpose.
func r116respAccepted(f string) string {
	switch {
	case (strings.HasPrefix(f, "openresponses ") || strings.HasPrefix(f, "quiverai ")) && strings.Contains(f, "openai-responses"):
		return "parity: TS open-responses parses the response with jsonSchema<OpenResponsesResponseBody>(() => ...), a type-only schema that accepts any body (open-responses-language-model.ts:403)"
	}
	return ""
}
