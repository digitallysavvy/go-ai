package ai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
)

// google-streamed-tool-order.test.ts. The TS local fetch is an in-memory
// RoundTripper: the first request gets the SSE groups, the second the JSON
// "Done" response; every request body is recorded.

type tsp9bGoogleTransport struct {
	mu       sync.Mutex
	sse      string
	requests []map[string]interface{}
}

func (g *tsp9bGoogleTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	var decoded map[string]interface{}
	_ = json.Unmarshal(body, &decoded)
	g.mu.Lock()
	g.requests = append(g.requests, decoded)
	n := len(g.requests)
	g.mu.Unlock()
	resp := &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Request: r}
	if n == 1 {
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = io.NopCloser(strings.NewReader(g.sse))
	} else {
		resp.Header.Set("Content-Type", "application/json")
		resp.Body = io.NopCloser(bytes.NewReader([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"Done"}]},"finishReason":"STOP","index":0}]}`)))
	}
	return resp, nil
}

type tsp9bObserved struct {
	Type      string      `json:"type"`
	Text      *string     `json:"text,omitempty"`
	ID        string      `json:"id,omitempty"`
	Name      string      `json:"name,omitempty"`
	Input     interface{} `json:"input,omitempty"`
	Signature string      `json:"signature,omitempty"`
}

// tsp9bSummarize is the TS summarize over the JSON of a content part.
func tsp9bSummarize(t *testing.T, part interface{}) tsp9bObserved {
	t.Helper()
	raw, err := json.Marshal(part)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	md, _ := m["providerMetadata"].(map[string]interface{})
	if md == nil {
		md, _ = m["providerOptions"].(map[string]interface{})
	}
	sig := ""
	for _, k := range []string{"google", "vertex", "googleVertex"} {
		if g, ok := md[k].(map[string]interface{}); ok {
			sig, _ = g["thoughtSignature"].(string)
			break
		}
	}
	typ, _ := m["type"].(string)
	if typ == "tool-call" {
		// Go ToolCallContent keeps a Gemini tool-call signature in its own
		// ThoughtSignature field (no providerMetadata on the part).
		if s, ok := m["thoughtSignature"].(string); ok && sig == "" {
			sig = s
		}
		id, _ := m["toolCallId"].(string)
		name, _ := m["toolName"].(string)
		return tsp9bObserved{Type: typ, ID: id, Name: name, Input: m["input"], Signature: sig}
	}
	text, _ := m["text"].(string)
	return tsp9bObserved{Type: typ, Text: &text, Signature: sig}
}

// TS: packages/ai/src/generate-text/google-streamed-tool-order.test.ts :: public Google signed-empty stream round trip > $name
func TestTSPortCore9b_GoogleSignedEmptyStreamRoundTrip(t *testing.T) {
	const signature = "b3BhcXVlLXN5bnRoZXRpYy1zaWduYXR1cmUvKz0="
	const callSignature = "Y2FsbC1zaWduYXR1cmU="
	m := tsp9bM
	args := m("query", "example", "options", m("limit", 0, "enabled", false))
	call := m("functionCall", m("id", "call-1", "name", "lookup", "args", args), "thoughtSignature", callSignature)
	noArgsCall := m("functionCall", m("id", "call-2", "name", "read_theme"))
	a, b := m("text", "A"), m("text", "B")
	r1, r2 := m("text", "R1", "thought", true), m("text", "R2", "thought", true)
	signedText := m("text", "", "thoughtSignature", signature)
	signedReasoning := m("text", "", "thought", true, "thoughtSignature", signature)
	str := func(s string) *string { return &s }
	text := func(v, sig string) tsp9bObserved { return tsp9bObserved{Type: "text", Text: str(v), Signature: sig} }
	reasoning := func(v, sig string) tsp9bObserved {
		return tsp9bObserved{Type: "reasoning", Text: str(v), Signature: sig}
	}
	lookup := tsp9bObserved{Type: "tool-call", ID: "call-1", Name: "lookup", Input: args, Signature: callSignature}
	readTheme := tsp9bObserved{Type: "tool-call", ID: "call-2", Name: "read_theme", Input: m()}
	type g = []interface{}
	cases := []struct {
		name     string
		groups   [][]interface{}
		expected []tsp9bObserved
		wire     []interface{}
	}{
		{"signed empty text after completed call", [][]interface{}{{a, call, signedText}}, []tsp9bObserved{text("A", ""), lookup, text("", signature)}, g{a, call, signedText}},
		{"separate events and no-args call", [][]interface{}{{a}, {noArgsCall}, {signedText}, {b}}, []tsp9bObserved{text("A", ""), readTheme, text("", signature), text("B", "")}, g{a, noArgsCall, signedText, b}},
		{"signed empty reasoning after completed call", [][]interface{}{{a, noArgsCall, signedReasoning, b}}, []tsp9bObserved{text("A", ""), readTheme, reasoning("", signature), text("B", "")}, g{a, noArgsCall, signedReasoning, b}},
		{"empty text between reasoning parts", [][]interface{}{{r1}, {signedText}, {r2}}, []tsp9bObserved{reasoning("R1", ""), text("", signature), reasoning("R2", "")}, g{r1, signedText, r2}},
		{"empty reasoning between reasoning parts", [][]interface{}{{r1, signedReasoning, r2}}, []tsp9bObserved{reasoning("R1", ""), reasoning("", signature), reasoning("R2", "")}, g{r1, signedReasoning, r2}},
		{"text-only trailing signature normalization", [][]interface{}{{a}, {signedText}}, []tsp9bObserved{text("A", signature)}, g{m("text", "A", "thoughtSignature", signature)}},
		{"unsigned empty text remains removed", [][]interface{}{{a, noArgsCall, m("text", ""), b}}, []tsp9bObserved{text("A", ""), readTheme, text("B", "")}, g{a, noArgsCall, b}},
	}
	tools := []types.Tool{
		{Name: "lookup", Parameters: m("type", "object", "properties", m("query", m("type", "string"), "options", m("type", "object",
			"properties", m("limit", m("type", "number"), "enabled", m("type", "boolean")), "required", g{"limit", "enabled"})), "required", g{"query", "options"})},
		{Name: "read_theme", Parameters: m("type", "object", "properties", m())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sse strings.Builder
			for i, parts := range tc.groups {
				cand := m("content", m("role", "model", "parts", parts), "index", 0)
				if i == len(tc.groups)-1 {
					cand["finishReason"] = "STOP"
				}
				sse.WriteString("data: " + tsp9bJSONText(t, m("candidates", g{cand})) + "\n\n")
			}
			transport := &tsp9bGoogleTransport{sse: sse.String()}
			model, err := google.New(google.Config{APIKey: "dummy-key", HTTPClient: &http.Client{Transport: transport}}).LanguageModel("gemini-2.5-flash")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			r, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "Synthetic preservation check", Tools: tools})
			if err != nil {
				t.Fatal(err)
			}
			var events []provider.StreamChunk
			s := r.Stream()
			for {
				c, err := s.Next()
				if err != nil {
					break
				}
				if c.Type == provider.ChunkTypeError {
					t.Fatalf("error part: %v", c.Err)
				}
				events = append(events, *c)
			}
			step := r.FinalStep()
			var content []tsp9bObserved
			for _, p := range step.Content {
				content = append(content, tsp9bSummarize(t, p))
			}
			wantJSON := tsp9bJSONText(t, tc.expected)
			if got := tsp9bJSONText(t, content); got != wantJSON {
				t.Fatalf("step content = %s\nwant %s", got, wantJSON)
			}
			var assistant *types.Message
			for i := range step.Response.Messages {
				if step.Response.Messages[i].Role == types.RoleAssistant {
					assistant = &step.Response.Messages[i]
					break
				}
			}
			if assistant == nil {
				t.Fatal("no assistant response message")
			}
			var replay []tsp9bObserved
			for _, p := range assistant.Content {
				replay = append(replay, tsp9bSummarize(t, p))
			}
			if got := tsp9bJSONText(t, replay); got != wantJSON {
				t.Fatalf("assistant message = %s\nwant %s", got, wantJSON)
			}
			expectedType := ""
			for _, p := range tc.expected {
				if p.Signature == signature {
					expectedType = p.Type
					break
				}
			}
			if expectedType != "" {
				signed := 0
				for _, e := range events {
					if tsp9bSummarize(t, map[string]interface{}{"type": "x", "providerMetadata": e.ProviderMetadata}).Signature != signature {
						continue
					}
					signed++
					if ct := string(e.Type); ct != expectedType && !strings.HasPrefix(ct, expectedType+"-") {
						t.Fatalf("signed event type %q, want a %s part", ct, expectedType)
					}
				}
				if signed == 0 {
					t.Fatal("no stream event carries the signature")
				}
			}

			messages := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Synthetic preservation check"}}}}
			messages = append(messages, step.Response.Messages...)
			if len(step.ToolCalls) > 0 {
				var results []types.ContentPart
				for _, c := range step.ToolCalls {
					results = append(results, types.ToolResultContent{ToolCallID: c.ID, ToolName: c.ToolName, Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: m("done", true)}})
				}
				messages = append(messages, types.Message{Role: types.RoleTool, Content: results})
			}
			messages = append(messages, types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue"}}})
			if _, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Tools: tools, Messages: messages}); err != nil {
				t.Fatal(err)
			}
			transport.mu.Lock()
			defer transport.mu.Unlock()
			if len(transport.requests) != 2 {
				t.Fatalf("requests = %d, want 2", len(transport.requests))
			}
			var expectedWire []interface{}
			for _, p := range tc.wire {
				pm := p.(map[string]interface{})
				if fc, ok := pm["functionCall"].(map[string]interface{}); ok {
					cp := m()
					for k, v := range pm {
						cp[k] = v
					}
					fcCopy := m()
					for k, v := range fc {
						fcCopy[k] = v
					}
					if _, ok := fcCopy["args"]; !ok {
						fcCopy["args"] = m()
					}
					cp["functionCall"] = fcCopy
					pm = cp
				}
				expectedWire = append(expectedWire, pm)
			}
			contents, _ := transport.requests[1]["contents"].([]interface{})
			var modelParts interface{}
			for _, c := range contents {
				if cm, _ := c.(map[string]interface{}); cm["role"] == "model" {
					modelParts = cm["parts"]
					break
				}
			}
			if got, want := tsp9bJSONText(t, modelParts), tsp9bJSONText(t, expectedWire); !reflect.DeepEqual(tsp9bDecode(t, got), tsp9bDecode(t, want)) {
				t.Fatalf("model wire parts = %s\nwant %s", got, want)
			}
			if last := tsp9bJSONText(t, contents[len(contents)-1]); !reflect.DeepEqual(tsp9bDecode(t, last), tsp9bDecode(t, `{"role":"user","parts":[{"text":"Continue"}]}`)) {
				t.Fatalf("last content = %s", last)
			}
		})
	}
}

func tsp9bDecode(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
