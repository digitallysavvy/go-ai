package subquadratic_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
)

// The encrypted reasoning trace of one turn comes back to SubQ on the next
// turn through the response messages of ai.GenerateText: reasoning text empty,
// the trace under providerMetadata.subquadratic.encryptedContent, then sent as
// reasoning_content (TS docs: "send the response messages back").
func TestR112subqEncryptedReasoningRoundTripThroughGenerateText(t *testing.T) {
	data, err := io.ReadAll(mustOpen(t, "testdata/chat-completion-encrypted-reasoning.json"))
	if err != nil {
		t.Fatal(err)
	}
	trace := string(data[strings.Index(string(data), "rt1."):])
	trace = trace[:strings.Index(trace, `"`)]

	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	model, err := subquadratic.New(subquadratic.Config{APIKey: "FAKE-test-key-EXAMPLE", BaseURL: srv.URL}).LanguageModel(subquadratic.ModelSavant14)
	if err != nil {
		t.Fatal(err)
	}
	first, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "What is 17*23?"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Text != "391" {
		t.Fatalf("text %q", first.Text)
	}
	messages := append([]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is 17*23?"}}}}, first.ResponseMessages...)
	messages = append(messages, types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "And 17*24?"}}})
	if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Messages: messages}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("%d requests", len(bodies))
	}
	if !strings.Contains(bodies[1], `"reasoning_content":"`+trace+`"`) || !strings.Contains(bodies[1], `"content":"391"`) {
		t.Fatalf("second request %s", bodies[1])
	}
	if strings.Contains(bodies[0], "reasoning_content") {
		t.Fatalf("first request %s", bodies[0])
	}
}

func mustOpen(t *testing.T, path string) io.Reader {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}
