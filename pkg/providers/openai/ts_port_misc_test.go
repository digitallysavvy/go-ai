package openai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of single cases from several openai TS test files.

// TS: packages/openai/src/completion/openai-completion-language-model.test.ts :: prompt validation (%s) > should include the content of an unexpected system message in the error
func TestTSPortCompletionUnexpectedSystemMessageInError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&calls, 1) }))
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).CompletionModel("gpt-3.5-turbo-instruct")
	if err != nil {
		t.Fatal(err)
	}
	prompt := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "misplaced system message"}}},
	}}
	const want = "Invalid prompt: Unexpected system message in prompt: misplaced system message"
	for _, method := range []string{"doGenerate", "doStream"} {
		t.Run(method, func(t *testing.T) {
			var err error
			if method == "doGenerate" {
				_, err = m.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: prompt})
			} else {
				_, err = m.DoStream(t.Context(), &provider.GenerateOptions{Prompt: prompt})
			}
			var ip *providererrors.InvalidPromptError
			if !errors.As(err, &ip) || err.Error() != want {
				t.Fatalf("err = %v, want InvalidPromptError %q", err, want)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("server calls = %d", calls)
	}
}
