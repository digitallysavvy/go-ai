// Provider key headers (x-api-key, api-key) must not follow a cross-origin
// redirect: the provider answers 307 to another local port.
package http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropicaws"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

func TestTransport2ProviderKeyHeadersStayOffTheRedirectTarget(t *testing.T) {
	for _, v := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AZURE_API_KEY", "DEEPSEEK_API_KEY", "MINIMAX_API_KEY", "ANTHROPIC_AWS_API_KEY", "OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "AWS_REGION"} {
		t.Setenv(v, "")
	}
	key := transport2ProviderFakeKey("sk-", "FAKEredirectkeybody")
	var mu sync.Mutex
	var foreign []string
	var first http.Header
	var firstRequests, redirectedRequests int
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		redirectedRequests++
		for k, vs := range r.Header {
			for _, v := range vs {
				if strings.Contains(v, key) {
					foreign = append(foreign, k)
				}
			}
		}
		mu.Unlock()
		http.Error(w, "{}", 400)
	}))
	defer b.Close()
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if firstRequests == 0 {
			first = r.Header.Clone()
		}
		firstRequests++
		mu.Unlock()
		http.Redirect(w, r, b.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer a.Close()

	aws, err := anthropicaws.New(anthropicaws.Config{BaseURL: a.URL + "/v1", APIKey: key, Region: "us-east-1", WorkspaceID: "w"})
	if err != nil {
		t.Fatal(err)
	}
	az, err := azure.New(azure.Config{BaseURL: a.URL + "/openai", APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name   string
		header string
		value  string
		lm     func() (provider.LanguageModel, error)
	}{
		{"openai", "Authorization", "Bearer " + key, func() (provider.LanguageModel, error) {
			return openai.New(openai.Config{BaseURL: a.URL + "/v1", APIKey: key}).ChatModel("gpt-x")
		}},
		{"anthropic", "X-Api-Key", key, func() (provider.LanguageModel, error) {
			return anthropic.New(anthropic.Config{BaseURL: a.URL + "/v1", APIKey: key}).LanguageModel("claude-x")
		}},
		{"anthropic-aws", "X-Api-Key", key, func() (provider.LanguageModel, error) { return aws.LanguageModel("claude-x") }},
		{"azure", "Api-Key", key, func() (provider.LanguageModel, error) { return az.ChatModel("dep") }},
		{"deepseek", "Authorization", "Bearer " + key, func() (provider.LanguageModel, error) {
			return deepseek.New(deepseek.Config{BaseURL: a.URL, APIKey: key}).LanguageModel("deepseek-chat")
		}},
		{"minimax", "Authorization", "Bearer " + key, func() (provider.LanguageModel, error) {
			return minimax.New(minimax.Config{BaseURL: a.URL + "/v1", APIKey: key}).LanguageModel("MiniMax-M2")
		}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			mu.Lock()
			foreign = nil
			first = nil
			firstRequests, redirectedRequests = 0, 0
			mu.Unlock()
			lm, err := r.lm()
			if err != nil {
				t.Fatal(err)
			}
			_, gerr := lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			mu.Lock()
			defer mu.Unlock()
			if firstRequests == 0 || redirectedRequests == 0 {
				t.Fatalf("first server received %d requests, redirect target received %d requests: %v", firstRequests, redirectedRequests, gerr)
			}
			if first.Get(r.header) != r.value {
				t.Errorf("first request did not carry the expected credential in %s", r.header)
			}
			if len(foreign) > 0 {
				t.Errorf("key reached the redirect target (another origin) in header(s) %v", foreign)
			}
		})
	}
}

// transport2ProviderFakeKey builds a visibly fake key from a prefix and a body.
// Generated test fixture, not a credential. Built from parts so that no source
// literal matches a token pattern.
func transport2ProviderFakeKey(prefix, body string) string { return prefix + body }
