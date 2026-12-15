package googlevertex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	googleprovider "github.com/digitallysavvy/go-ai/pkg/providers/google"
)

// Ports of the "completed function call and text stream order" describe block
// of packages/google/src/google-language-model.test.ts. TS loops the cases over
// provider names google.generative-ai and google.vertex.chat; here each test
// builds both through their Go providers (google.New and googlevertex.New,
// explicit synthetic base URL, fake transport) and runs the same assertions
// as one subtest per provider.

const (
	tsOrderSignature = "c3ludGhldGljLXNpZ25hdHVyZS8rPQ=="
	tsOrderInput     = `{"query":"example","options":{"limit":0,"enabled":false}}`
)

func tsOrderModel(t *testing.T, providerName string, c *tsVertexCapture) provider.LanguageModel {
	t.Helper()
	gen := func() string { return "generated-call-id" }
	hc := &http.Client{Transport: c}
	if providerName == "google.vertex.chat" {
		p, err := New(Config{Project: "p", Location: "l", AccessToken: "dummy-key", BaseURL: "https://synthetic.invalid/v1beta", HTTPClient: hc, GenerateID: gen})
		if err != nil {
			t.Fatal(err)
		}
		m, err := p.LanguageModel("gemini-2.5-flash")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	p := googleprovider.New(googleprovider.Config{APIKey: "dummy-key", BaseURL: "https://synthetic.invalid/v1beta", HTTPClient: hc, GenerateID: gen})
	m, err := p.LanguageModel("gemini-2.5-flash")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

var tsOrderProviders = []string{"google.generative-ai", "google.vertex.chat"}

func tsOrderMetaKey(providerName string) string {
	if strings.Contains(providerName, "vertex") {
		return "vertex"
	}
	return "google"
}

const (
	tsA          = `{"text":"A"}`
	tsB          = `{"text":"B"}`
	tsC          = `{"text":"C"}`
	tsFirstCall  = `{"functionCall":{"id":"call-1","name":"lookup","args":` + tsOrderInput + `},"thoughtSignature":"` + tsOrderSignature + `"}`
	tsSecondCall = `{"functionCall":{"id":"call-2","name":"read_theme"}}`
	tsCall1      = `call:call-1:lookup:` + tsOrderInput
	tsCall2      = `call:call-2:read_theme:{}`
)

func tsOrderSSE(groups [][]string) string {
	var evs []string
	for i, parts := range groups {
		fin := ""
		if i == len(groups)-1 {
			fin = `,"finishReason":"STOP"`
		}
		evs = append(evs, fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[%s]},"index":0%s}]}`, strings.Join(parts, ","), fin))
	}
	return tsVertexSSE(evs...)
}

func chunkInput(c *provider.StreamChunk) string {
	if c.ToolCall.RawArguments != "" {
		return c.ToolCall.RawArguments
	}
	b, _ := json.Marshal(c.ToolCall.Arguments)
	return string(b)
}

// projectContent mirrors the TS helper of the same name.
func tsProjectStream(chunks []*provider.StreamChunk) []string {
	var out []string
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeText:
			if n := len(out); n > 0 && strings.HasPrefix(out[n-1], "text:") {
				out[n-1] += c.Text
			} else {
				out = append(out, "text:"+c.Text)
			}
		case provider.ChunkTypeToolCall:
			out = append(out, "call:"+c.ToolCall.ID+":"+c.ToolCall.ToolName+":"+chunkInput(c))
		}
	}
	return out
}

func tsOrderStream(t *testing.T, providerName string, groups [][]string) []*provider.StreamChunk {
	t.Helper()
	m := tsOrderModel(t, providerName, &tsVertexCapture{resp: tsOrderSSE(groups), sse: true})
	return streamAll(t, m, &provider.GenerateOptions{Prompt: tsVertexHello()})
}

func tsMetaSignature(t *testing.T, raw json.RawMessage, key string) any {
	t.Helper()
	if len(raw) == 0 {
		return nil
	}
	var md map[string]map[string]any
	if err := json.Unmarshal(raw, &md); err != nil {
		t.Fatalf("metadata %s: %v", raw, err)
	}
	return md[key]["thoughtSignature"]
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > $name
func TestTSPortStreamOrderCases(t *testing.T) {
	cases := []struct {
		name     string
		groups   [][]string
		expected []string
	}{
		{"one event, call between text", [][]string{{tsA, tsFirstCall, tsB}}, []string{"text:A", tsCall1, "text:B"}},
		{"separate events, call between text", [][]string{{tsA}, {tsFirstCall}, {tsB}}, []string{"text:A", tsCall1, "text:B"}},
		{"call before text", [][]string{{tsFirstCall, tsA}}, []string{tsCall1, "text:A"}},
		{"call after text", [][]string{{tsA, tsFirstCall}}, []string{"text:A", tsCall1}},
		{"multiple calls within one event", [][]string{{tsA, tsFirstCall, tsB, tsSecondCall, tsC}}, []string{"text:A", tsCall1, "text:B", tsCall2, "text:C"}},
		{"multiple calls over events", [][]string{{tsFirstCall}, {tsA, tsSecondCall}, {tsB}}, []string{tsCall1, "text:A", tsCall2, "text:B"}},
		{"adjacent calls including a no-args call", [][]string{{tsFirstCall, tsSecondCall}}, []string{tsCall1, tsCall2}},
		{"no-args call between text", [][]string{{tsA, tsSecondCall, tsB}}, []string{"text:A", tsCall2, "text:B"}},
		{"adjacent text within and across events", [][]string{{tsA, tsB}, {tsC}}, []string{"text:ABC"}},
	}
	for _, pn := range tsOrderProviders {
		for _, tc := range cases {
			t.Run(pn+"/"+tc.name, func(t *testing.T) {
				events := tsOrderStream(t, pn, tc.groups)
				for _, e := range events {
					if e.Type == provider.ChunkTypeError {
						t.Fatalf("error chunk: %+v", e)
					}
				}
				if got := tsProjectStream(events); !reflect.DeepEqual(got, tc.expected) {
					t.Fatalf("content = %q, want %q", got, tc.expected)
				}
				// A completed call is a content boundary, so the text part must close.
				open, seen := "", map[string]bool{}
				isOpen := false
				for _, e := range events {
					switch e.Type {
					case provider.ChunkTypeTextStart:
						if isOpen {
							t.Fatalf("text-start while %q open", open)
						}
						isOpen, open = true, e.ID
						if seen[e.ID] {
							t.Fatalf("duplicate text id %q", e.ID)
						}
						seen[e.ID] = true
					case provider.ChunkTypeText:
						if !isOpen || e.ID != open {
							t.Fatalf("text delta id %q, open %q (%v)", e.ID, open, isOpen)
						}
					case provider.ChunkTypeTextEnd:
						if !isOpen || e.ID != open {
							t.Fatalf("text-end id %q, open %q (%v)", e.ID, open, isOpen)
						}
						isOpen = false
					case provider.ChunkTypeToolCall:
						if isOpen {
							t.Fatal("tool-call while text open")
						}
					}
				}
				if isOpen {
					t.Fatal("text left open")
				}
				for _, e := range events {
					if e.Type == provider.ChunkTypeToolCall && e.ToolCall.ID == "call-1" {
						if got := chunkInput(e); got != tsOrderInput {
							t.Fatalf("input = %s", got)
						}
						if got := tsMetaSignature(t, e.ProviderMetadata, tsOrderMetaKey(pn)); got != tsOrderSignature {
							t.Fatalf("thoughtSignature = %v", got)
						}
					}
				}
			})
		}
	}
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > preserves a completed call without a provider ID
func TestTSPortStreamOrderCallWithoutProviderID(t *testing.T) {
	for _, pn := range tsOrderProviders {
		t.Run(pn, func(t *testing.T) {
			events := tsOrderStream(t, pn, [][]string{{tsA, `{"functionCall":{"name":"read_theme"}}`, tsB}})
			want := []string{"text:A", "call:generated-call-id:read_theme:{}", "text:B"}
			if got := tsProjectStream(events); !reflect.DeepEqual(got, want) {
				t.Fatalf("content = %q, want %q", got, want)
			}
		})
	}
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > does not discard an opaque signature on empty text after a completed call
func TestTSPortStreamOrderKeepsSignatureOnEmptyText(t *testing.T) {
	for _, pn := range tsOrderProviders {
		t.Run(pn, func(t *testing.T) {
			events := tsOrderStream(t, pn, [][]string{{tsA, tsSecondCall, `{"text":"","thoughtSignature":"` + tsOrderSignature + `"}`}})
			key := tsOrderMetaKey(pn)
			callIndex := -1
			for i, e := range events {
				if e.Type == provider.ChunkTypeError {
					t.Fatalf("error chunk: %+v", e)
				}
				if callIndex < 0 && e.Type == provider.ChunkTypeToolCall {
					callIndex = i
				}
			}
			if callIndex < 0 || callIndex+4 > len(events) {
				t.Fatalf("no tool call / signature block in %d events", len(events))
			}
			blk := events[callIndex+1 : callIndex+4]
			wantTypes := []provider.ChunkType{provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd}
			for i, e := range blk {
				if e.Type != wantTypes[i] || e.ID != "1" {
					t.Fatalf("block[%d] = %s id %q, want %s id 1", i, e.Type, e.ID, wantTypes[i])
				}
			}
			if got := tsMetaSignature(t, blk[0].ProviderMetadata, key); got != tsOrderSignature {
				t.Fatalf("text-start signature = %v", got)
			}
			if blk[1].Text != "" {
				t.Fatalf("delta = %q", blk[1].Text)
			}
			if e := events[callIndex]; e.ToolCall.ID != "call-2" || chunkInput(e) != "{}" {
				t.Fatalf("call = %+v", e.ToolCall)
			}
			found := false
			for _, e := range events {
				if tsMetaSignature(t, e.ProviderMetadata, key) == tsOrderSignature {
					found = true
				}
			}
			if !found {
				t.Fatal("no event carries the signature")
			}
		})
	}
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > keeps non-streaming text and call content order
func TestTSPortStreamOrderNonStreamingContent(t *testing.T) {
	for _, pn := range tsOrderProviders {
		t.Run(pn, func(t *testing.T) {
			resp := `{"candidates":[{"content":{"role":"model","parts":[` + strings.Join([]string{tsA, tsFirstCall, tsB, tsSecondCall, tsC}, ",") + `]},"finishReason":"STOP","index":0}]}`
			m := tsOrderModel(t, pn, &tsVertexCapture{resp: resp})
			r, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsVertexHello()})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range r.Content {
				switch v := p.(type) {
				case types.TextContent:
					if n := len(got); n > 0 && strings.HasPrefix(got[n-1], "text:") {
						got[n-1] += v.Text
					} else {
						got = append(got, "text:"+v.Text)
					}
				case types.ToolCallContent:
					got = append(got, "call:"+v.ToolCallID+":"+v.ToolName+":"+v.Input)
				}
			}
			want := []string{"text:A", tsCall1, "text:B", tsCall2, "text:C"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("content = %q, want %q", got, want)
			}
		})
	}
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > preserves text order around a terminal partialArgs function call
// The TS case runs for the Vertex provider only.
func TestTSPortStreamOrderTerminalPartialArgs(t *testing.T) {
	events := tsOrderStream(t, "google.vertex.chat", [][]string{{tsA,
		`{"functionCall":{"id":"partial-complete","name":"lookup","partialArgs":[{"jsonPath":"$.query","stringValue":"example"}],"willContinue":false},"thoughtSignature":"` + tsOrderSignature + `"}`, tsB}})
	callIndex := -1
	var starts []string
	for i, e := range events {
		if e.Type == provider.ChunkTypeError {
			t.Fatalf("error chunk: %+v", e)
		}
		if callIndex < 0 && e.Type == provider.ChunkTypeToolCall {
			callIndex = i
		}
		if e.Type == provider.ChunkTypeTextStart {
			starts = append(starts, e.ID)
		}
	}
	if callIndex < 0 {
		t.Fatal("no tool call")
	}
	closed := false
	for _, e := range events[:callIndex] {
		if e.Type == provider.ChunkTypeTextEnd {
			closed = true
		}
	}
	if !closed {
		t.Fatal("no text-end before the tool call")
	}
	if !reflect.DeepEqual(starts, []string{"0", "1"}) {
		t.Fatalf("text-start ids = %q", starts)
	}
	want := []string{"text:A", `call:partial-complete:lookup:{"query":"example"}`, "text:B"}
	if got := tsProjectStream(events); !reflect.DeepEqual(got, want) {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: completed function call and text stream order > providerName > preserves streamed content order and opaque signature in a follow-up request
func TestTSPortStreamOrderFollowUpRequest(t *testing.T) {
	for _, pn := range tsOrderProviders {
		t.Run(pn, func(t *testing.T) {
			events := tsOrderStream(t, pn, [][]string{{tsA, tsFirstCall, tsB}})
			var assistant []types.ContentPart
			for _, e := range events {
				switch e.Type {
				case provider.ChunkTypeText:
					assistant = append(assistant, types.TextContent{Text: e.Text})
				case provider.ChunkTypeToolCall:
					var opts map[string]interface{}
					if len(e.ProviderMetadata) > 0 {
						if err := json.Unmarshal(e.ProviderMetadata, &opts); err != nil {
							t.Fatal(err)
						}
					}
					args := map[string]interface{}{}
					if err := json.Unmarshal([]byte(chunkInput(e)), &args); err != nil {
						t.Fatal(err)
					}
					assistant = append(assistant, types.ToolCallContent{ToolCallID: e.ToolCall.ID, ToolName: e.ToolCall.ToolName, Arguments: args, Input: chunkInput(e), ProviderOptions: opts})
				}
			}
			c := &tsVertexCapture{resp: `{"candidates":[{"content":{"role":"model","parts":[{"text":"Done"}]},"finishReason":"STOP","index":0}]}`}
			m := tsOrderModel(t, pn, c)
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
				{Role: types.RoleAssistant, Content: assistant},
				{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-1", ToolName: "lookup",
					Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"answer": "example"}}}}},
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue"}}},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			contents := c.body(t)["contents"].([]any)
			fc := map[string]any{"name": "lookup", "args": map[string]any{"query": "example", "options": map[string]any{"limit": 0, "enabled": false}}}
			if pn != "google.vertex.chat" {
				fc["id"] = "call-1"
			}
			jsonEq(t, contents[1], map[string]any{"role": "model", "parts": []any{
				map[string]any{"text": "A"},
				map[string]any{"functionCall": fc, "thoughtSignature": tsOrderSignature},
				map[string]any{"text": "B"},
			}})
			jsonEq(t, contents[len(contents)-1], map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Continue"}}})
		})
	}
}
