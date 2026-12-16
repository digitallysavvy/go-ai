package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go twins of packages/openai/src/responses/openai-responses-api.test.ts.
// TS validates a value against the chunk or response zod schema; Go has no
// schema object, so accept and reject are observed where the value is
// decoded: a stream event that does not fit its type becomes an error part
// (reject), a response body is decoded by DoGenerate.

func tsraStream(t *testing.T, event string) (chunks []*provider.StreamChunk, err error) {
	t.Helper()
	s := newResponsesStream(io.NopCloser(strings.NewReader("data: "+event+"\n\n")), false)
	for {
		c, e := s.Next()
		if e != nil {
			if e != io.EOF {
				err = e
			}
			return chunks, err
		}
		chunks = append(chunks, c)
	}
}

func tsraRejected(chunks []*provider.StreamChunk, err error) bool {
	if err != nil {
		return true
	}
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeError {
			return true
		}
	}
	return false
}

func tsraJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func tsraDoGenerate(t *testing.T, body string) (*types.GenerateResult, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).LanguageModel("gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	return m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > %s > rejects events with $name
func TestTSPortResponsesAPIRejectsOutputItemEventsWithBadItem(t *testing.T) {
	for _, typ := range []string{"response.output_item.added", "response.output_item.done"} {
		for name, item := range map[string]map[string]interface{}{
			"missing item":    {},
			"null item":       {"item": nil},
			"non-object item": {"item": "invalid"},
			"type-less item":  {"item": map[string]interface{}{"id": "item_1"}},
		} {
			ev := map[string]interface{}{"type": typ, "output_index": 0}
			for k, v := range item {
				ev[k] = v
			}
			chunks, err := tsraStream(t, tsraJSON(t, ev))
			if !tsraRejected(chunks, err) {
				t.Errorf("%s with %s was accepted (chunks %d)", typ, name, len(chunks))
			}
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > %s local_shell_call > accepts valid events
func TestTSPortResponsesAPIAcceptsLocalShellCallEvents(t *testing.T) {
	for _, typ := range []string{"response.output_item.added", "response.output_item.done"} {
		status := "completed"
		if typ == "response.output_item.added" {
			status = "in_progress"
		}
		ev := map[string]interface{}{"type": typ, "output_index": 0, "item": map[string]interface{}{
			"id": "item_1", "type": "local_shell_call", "call_id": "call_1", "status": status,
			"action": map[string]interface{}{"type": "exec", "command": []string{"ls"}, "env": map[string]interface{}{}},
		}}
		chunks, err := tsraStream(t, tsraJSON(t, ev))
		if tsraRejected(chunks, err) {
			t.Errorf("%s: valid local_shell_call rejected (err %v)", typ, err)
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > %s local_shell_call > rejects events without output_index
func TestTSPortResponsesAPIRejectsLocalShellCallWithoutOutputIndex(t *testing.T) {
	for _, typ := range []string{"response.output_item.added", "response.output_item.done"} {
		status := "completed"
		if typ == "response.output_item.added" {
			status = "in_progress"
		}
		ev := map[string]interface{}{"type": typ, "item": map[string]interface{}{
			"id": "item_1", "type": "local_shell_call", "call_id": "call_1", "status": status,
			"action": map[string]interface{}{"type": "exec", "command": []string{"ls"}, "env": map[string]interface{}{}},
		}}
		chunks, err := tsraStream(t, tsraJSON(t, ev))
		if !tsraRejected(chunks, err) {
			t.Errorf("%s without output_index was accepted", typ)
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > accepts valid function call arguments done events
func TestTSPortResponsesAPIAcceptsFunctionCallArgumentsDone(t *testing.T) {
	chunks, err := tsraStream(t, `{"type":"response.function_call_arguments.done","item_id":"item_1","output_index":0,"arguments":"{\"city\":\"Berlin\"}"}`)
	if tsraRejected(chunks, err) {
		t.Fatalf("valid event rejected (err %v)", err)
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > rejects malformed function call arguments done events
func TestTSPortResponsesAPIRejectsMalformedFunctionCallArgumentsDone(t *testing.T) {
	chunks, err := tsraStream(t, `{"type":"response.function_call_arguments.done","item_id":"item_1","arguments":"{\"city\":\"Berlin\"}"}`)
	if !tsraRejected(chunks, err) {
		t.Fatal("event without output_index was accepted")
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > %s > accepts responses with $name
func TestTSPortResponsesAPIAcceptsCompletedWithMissingOrNullUsage(t *testing.T) {
	for _, typ := range []string{"response.completed", "response.incomplete"} {
		for name, resp := range map[string]string{"missing usage": `{}`, "null usage": `{"usage":null}`} {
			chunks, err := tsraStream(t, `{"type":"`+typ+`","response":`+resp+`}`)
			if tsraRejected(chunks, err) {
				t.Errorf("%s with %s rejected (err %v)", typ, name, err)
			}
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesChunkSchema > accepts $type events
func TestTSPortResponsesAPIAcceptsRefusalEvents(t *testing.T) {
	for _, ev := range []string{
		`{"type":"response.refusal.delta","content_index":0,"delta":"I'm sorry","item_id":"msg_1","output_index":0,"sequence_number":4}`,
		`{"type":"response.refusal.done","content_index":0,"item_id":"msg_1","output_index":0,"refusal":"I'm sorry, I can't assist with that.","sequence_number":5}`,
	} {
		chunks, err := tsraStream(t, ev)
		if tsraRejected(chunks, err) {
			t.Errorf("%s rejected (err %v)", ev, err)
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: OpenAI Responses usage schemas > accepts failed events with null usage
func TestTSPortResponsesAPIAcceptsFailedEventWithNullUsage(t *testing.T) {
	chunks, err := tsraStream(t, `{"type":"response.failed","sequence_number":1,"response":{"usage":null}}`)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeError {
			// An event with no response.error is not an error part: only a
			// decode failure would put one here.
			t.Fatalf("error chunk for a failed event with null usage: %+v", c)
		}
	}
}

const tsraUsageJSON = `{"input_tokens":12,"input_tokens_details":{"cached_tokens":2,"cache_write_tokens":1,"orchestration_input_tokens":4,"orchestration_input_cached_tokens":3,"future_input_detail":{"tokens":5}},"output_tokens":8,"output_tokens_details":{"reasoning_tokens":3,"orchestration_output_tokens":2,"future_output_detail":["preserved"]},"total_tokens":20,"future_usage_field":{"value":true}}`

func tsraRefusalResponse(content string) string {
	return `{"id":"resp_1","output":[{"type":"message","id":"msg_1","role":"assistant","content":` + content + `}]}`
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesResponseSchema > accepts refusal content parts in message output items
func TestTSPortResponsesAPIAcceptsRefusalContentParts(t *testing.T) {
	res, err := tsraDoGenerate(t, tsraRefusalResponse(`[{"type":"refusal","refusal":"I'm sorry, I can't assist with that."}]`))
	if err != nil || res == nil {
		t.Fatalf("response with a refusal part rejected: %v", err)
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: openaiResponsesResponseSchema > accepts text and refusal content parts in the same message
func TestTSPortResponsesAPIAcceptsTextAndRefusalInTheSameMessage(t *testing.T) {
	res, err := tsraDoGenerate(t, tsraRefusalResponse(`[{"type":"output_text","text":"partial","annotations":[]},{"type":"refusal","refusal":"I can't assist with that."}]`))
	if err != nil || res == nil {
		t.Fatalf("response with text and refusal parts rejected: %v", err)
	}
	if !strings.Contains(res.Text, "partial") {
		t.Fatalf("text part lost: %q", res.Text)
	}
}

// tsraUsageCases are the four carriers of a usage object: a normal response
// body, and completed, incomplete and failed events.
func tsraUsageCases(usage string) map[string]string {
	return map[string]string{
		"normal response":  `{"id":"resp_1","output":[],"usage":` + usage + `}`,
		"completed event":  `{"type":"response.completed","response":{"usage":` + usage + `}}`,
		"incomplete event": `{"type":"response.incomplete","response":{"usage":` + usage + `}}`,
		"failed event":     `{"type":"response.failed","sequence_number":1,"response":{"usage":` + usage + `}}`,
	}
}

// tsraAccepted runs one carrier and reports whether its usage was accepted;
// for events it also returns the finish chunk.
func tsraAccepted(t *testing.T, name, body string) (ok bool, usageRaw map[string]interface{}) {
	t.Helper()
	if name == "normal response" {
		res, err := tsraDoGenerate(t, body)
		if err != nil || res == nil {
			return false, nil
		}
		return true, res.Usage.Raw
	}
	chunks, err := tsraStream(t, body)
	if tsraRejected(chunks, err) {
		return false, nil
	}
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeFinish && c.Usage != nil {
			return true, c.Usage.Raw
		}
	}
	return true, nil
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: OpenAI Responses usage schemas > preserves complete usage for $name
func TestTSPortResponsesAPIPreservesCompleteUsage(t *testing.T) {
	var want map[string]interface{}
	if err := json.Unmarshal([]byte(tsraUsageJSON), &want); err != nil {
		t.Fatal(err)
	}
	for name, body := range tsraUsageCases(tsraUsageJSON) {
		ok, raw := tsraAccepted(t, name, body)
		if !ok {
			t.Errorf("%s: complete usage rejected", name)
			continue
		}
		if !reflect.DeepEqual(raw, want) {
			t.Errorf("%s: raw usage = %v, want %v", name, raw, want)
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: OpenAI Responses usage schemas > rejects invalid total_tokens for $name
func TestTSPortResponsesAPIRejectsInvalidTotalTokens(t *testing.T) {
	bad := strings.Replace(tsraUsageJSON, `"total_tokens":20`, `"total_tokens":"20"`, 1)
	for name, body := range tsraUsageCases(bad) {
		if ok, _ := tsraAccepted(t, name, body); ok {
			t.Errorf("%s: total_tokens \"20\" accepted", name)
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-api.test.ts :: OpenAI Responses usage schemas > rejects invalid $name values
func TestTSPortResponsesAPIRejectsInvalidUsageValues(t *testing.T) {
	for name, bad := range map[string]string{
		"input_tokens":                           strings.Replace(tsraUsageJSON, `"input_tokens":12`, `"input_tokens":"12"`, 1),
		"input_tokens_details.cached_tokens":     strings.Replace(tsraUsageJSON, `"cached_tokens":2`, `"cached_tokens":"2"`, 1),
		"output_tokens":                          strings.Replace(tsraUsageJSON, `"output_tokens":8`, `"output_tokens":"8"`, 1),
		"output_tokens_details.reasoning_tokens": strings.Replace(tsraUsageJSON, `"reasoning_tokens":3`, `"reasoning_tokens":"3"`, 1),
	} {
		if ok, _ := tsraAccepted(t, "normal response", `{"id":"resp_1","output":[],"usage":`+bad+`}`); ok {
			t.Errorf("%s: invalid value accepted", name)
		}
	}
}
