package subquadratic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r112subqFakeKey builds the mock API key used by these tests. Generated test
// fixture, not a credential. Built from parts so that no source literal
// matches a token pattern.
func r112subqFakeKey(body string) string { return "FAKE" + "-" + body }

const r112subqKey = "FAKE-test-key-EXAMPLE"

func r112subqFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func r112subqFixtureJSON(t testing.TB, name string) map[string]interface{} {
	t.Helper()
	var v map[string]interface{}
	if err := json.Unmarshal(r112subqFixture(t, name), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// r112subqRequest is one request the fake server saw.
type r112subqRequest struct {
	method  string
	path    string
	headers http.Header
	raw     string
}

// r112subqServer is a loopback server that records every request and replies
// with one configurable response.
type r112subqServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []r112subqRequest
	status   int
	ctype    string
	body     string
	respond  func(w http.ResponseWriter, r *http.Request) bool
}

func r112subqNewServer(t testing.TB, status int, ctype, body string) *r112subqServer {
	t.Helper()
	s := &r112subqServer{status: status, ctype: ctype, body: body}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.requests = append(s.requests, r112subqRequest{method: r.Method, path: r.URL.Path, headers: r.Header.Clone(), raw: string(raw)})
		respond := s.respond
		s.mu.Unlock()
		if respond != nil && respond(w, r) {
			return
		}
		w.Header().Set("Content-Type", s.ctype)
		w.Header().Set("x-trace", "trace-1")
		w.WriteHeader(s.status)
		_, _ = io.WriteString(w, s.body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *r112subqServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *r112subqServer) only(t testing.TB) r112subqRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) != 1 {
		t.Fatalf("server saw %d requests, want 1", len(s.requests))
	}
	return s.requests[0]
}

func r112subqChatServer(t testing.TB, body string) *r112subqServer {
	return r112subqNewServer(t, 200, "application/json", body)
}

func r112subqStreamServer(t testing.TB, body string) *r112subqServer {
	return r112subqNewServer(t, 200, "text/event-stream", body)
}

// r112subqChatModel builds a chat model against the server.
func r112subqChatModel(t testing.TB, s *r112subqServer, cfg Config) provider.LanguageModel {
	t.Helper()
	cfg.BaseURL = s.URL
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cfg.APIKey = r112subqKey
	}
	m, err := New(cfg).LanguageModel("subq-savant-1.4")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func r112subqPrompt(text string) types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}}}
}

const r112subqQuestion = "What is 17*23? Reply with only the number."

func r112subqGenerate(t testing.TB, m provider.LanguageModel, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	t.Helper()
	if opts.Prompt.Messages == nil && opts.Prompt.Text == "" {
		opts.Prompt = r112subqPrompt(r112subqQuestion)
	}
	return m.DoGenerate(context.Background(), opts)
}

func r112subqDrain(t testing.TB, s provider.TextStream) []*provider.StreamChunk {
	t.Helper()
	var chunks []*provider.StreamChunk
	for {
		c, err := s.Next()
		if err != nil {
			if err == io.EOF {
				return chunks
			}
			t.Fatalf("stream error: %v", err)
		}
		if c == nil {
			return chunks
		}
		chunks = append(chunks, c)
	}
}

func r112subqLevel(l types.ReasoningLevel) *types.ReasoningLevel { return &l }

func r112subqFloat(v float64) *float64 { return &v }

// r112subqDecisionCall is the TS decision test's `options`.
func r112subqDecisionCall() provider.DecisionCallOptions {
	return provider.DecisionCallOptions{
		State: []provider.DecisionStatePart{provider.DecisionTextPart("I was charged twice for my subscription this month and nobody has answered my emails for a week. Fix this now.")},
		Questions: map[string]provider.DecisionQuestion{
			"department": {Type: "choice", Instructions: "Which team should handle this?", Criteria: map[string]interface{}{
				"billing": "Payments, invoicing, refunds", "technical": "Bugs, outages, integrations", "sales": "Pricing, upgrades, new accounts",
			}},
			"is_urgent":   {Type: "boolean", Instructions: "Does this convey urgency?"},
			"frustration": {Type: "score", Instructions: "How frustrated is the customer?", Criteria: []interface{}{"Calm", "Frustrated", "Very angry"}},
		},
		QuestionOrder: []string{"department", "is_urgent", "frustration"},
		CriteriaOrder: map[string][]string{"department": {"billing", "technical", "sales"}},
	}
}

func r112subqDecisionModel(t testing.TB, s *r112subqServer, cfg Config) provider.DecisionModel {
	t.Helper()
	cfg.BaseURL = s.URL + "/"
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cfg.APIKey = r112subqKey
	}
	m, err := New(cfg).DecisionModel("subq-snap-1.2")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func r112subqFileData(mediaType string, data []byte) provider.DecisionStatePart {
	return provider.DecisionFilePart(types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, Data: data}})
}

func r112subqFileString(mediaType, data string) provider.DecisionStatePart {
	return provider.DecisionFilePart(types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, DataString: data}})
}

var r112subqPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}

func r112subqJSONString(t testing.TB, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func r112subqContains(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
