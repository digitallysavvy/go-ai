package openai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/openai-compatible/src/completion/openai-compatible-completion-language-model.test.ts:
// createOpenAICompatible({name: 'test-provider'}).completionModel('gpt-3.5-turbo-instruct').

func tsCompatCompletionModel(t *testing.T, baseURL string) provider.LanguageModel {
	t.Helper()
	m, err := New(Config{APIKey: "k", BaseURL: baseURL, OpenAICompatible: true, Name: "test-provider", CompletionProviderName: "test-provider.completion"}).CompletionModel("gpt-3.5-turbo-instruct")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TS: packages/openai-compatible/src/completion/openai-compatible-completion-language-model.test.ts :: prompt validation (%s) > should include the content of an unexpected system message in the error
func TestTSPortCompatCompletionUnexpectedSystemMessage(t *testing.T) {
	prompt := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "misplaced system message"}}},
	}}
	srv := newTSCompatServer(t, "application/json", `{}`)
	m := tsCompatCompletionModel(t, srv.URL)
	for _, method := range []string{"doGenerate", "doStream"} {
		t.Run(method, func(t *testing.T) {
			var err error
			if method == "doGenerate" {
				_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt})
			} else {
				var st provider.TextStream
				st, err = m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: prompt})
				if st != nil {
					_ = st.Close()
				}
			}
			var ipe *providererrors.InvalidPromptError
			if !errors.As(err, &ipe) || err.Error() != "Invalid prompt: Unexpected system message in prompt: misplaced system message" {
				t.Fatalf("err = %v (%T), want the InvalidPromptError naming the message", err, err)
			}
			if n := len(srv.calls()); n != 0 {
				t.Fatalf("server calls = %d, want none", n)
			}
		})
	}
}

// The TS error part carries the stream's error object; Go's error chunk
// carries its message as Text and a structured error. The finish part has
// the unified reason error, no raw reason and no usage.
// TS: packages/openai-compatible/src/completion/openai-compatible-completion-language-model.test.ts :: doStream > should handle error stream parts
func TestTSPortCompatCompletionErrorStreamParts(t *testing.T) {
	const msg = "The server had an error processing your request. Sorry about that! You can retry your request, or contact us through our help center at help.openai.com if you keep seeing this error."
	srv := newTSCompatServer(t, "text/event-stream", `data: {"error":{"message":"`+msg+`","type":"server_error","param":null,"code":null}}`+"\n\ndata: [DONE]\n\n")
	st, err := tsCompatCompletionModel(t, srv.URL).DoStream(context.Background(), &provider.GenerateOptions{Prompt: tsCompatPrompt()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck
	var chunks []*provider.StreamChunk
	for {
		c, err := st.Next()
		if err != nil {
			break
		}
		chunks = append(chunks, c)
	}
	var kinds []provider.ChunkType
	for _, c := range chunks {
		if c.Type != provider.ChunkTypeStreamStart {
			kinds = append(kinds, c.Type)
		}
	}
	if len(kinds) != 2 || kinds[0] != provider.ChunkTypeError || kinds[1] != provider.ChunkTypeFinish {
		t.Fatalf("chunk types = %v, want error then finish", kinds)
	}
	var errChunk, finish *provider.StreamChunk
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeError:
			errChunk = c
		case provider.ChunkTypeFinish:
			finish = c
		}
	}
	if errChunk.Text != msg || errChunk.Err == nil {
		t.Fatalf("error chunk = %q / %v, want the server's message", errChunk.Text, errChunk.Err)
	}
	if finish.FinishReason != types.FinishReasonError || finish.RawFinishReason != "" {
		t.Fatalf("finish = %v / %q, want error and no raw reason", finish.FinishReason, finish.RawFinishReason)
	}
	if u := finish.Usage; u != nil && (u.InputTokens != nil || u.OutputTokens != nil || u.Raw != nil || u.InputDetails != nil && (u.InputDetails.NoCacheTokens != nil || u.InputDetails.CacheReadTokens != nil) || u.OutputDetails != nil && (u.OutputDetails.TextTokens != nil || u.OutputDetails.ReasoningTokens != nil)) {
		t.Fatalf("usage = %#v, want every field unset", u)
	}
}
