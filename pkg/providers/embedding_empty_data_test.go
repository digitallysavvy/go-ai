package providers_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/ollama"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	"github.com/digitallysavvy/go-ai/pkg/providers/together"
	"github.com/digitallysavvy/go-ai/pkg/providers/voyage"
)

// A 2xx embedding response with no embeddings must not panic DoEmbed (it
// indexed [0] unchecked); it returns the TS embed() error instead.
func TestDoEmbedEmptyEmbeddingsDoesNotPanic(t *testing.T) {
	const compat = `{"object":"list","data":[],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`
	cases := map[string]struct {
		body string
		mk   func(url string) (provider.EmbeddingModel, error)
	}{
		"alibaba": {`{"output":{"embeddings":[]},"usage":{"total_tokens":1}}`, func(u string) (provider.EmbeddingModel, error) {
			return alibaba.New(alibaba.Config{APIKey: "k", EmbeddingBaseURL: u}).EmbeddingModel("m")
		}},
		"azure": {compat, func(u string) (provider.EmbeddingModel, error) {
			p, err := azure.New(azure.Config{APIKey: "k", BaseURL: u})
			if err != nil {
				return nil, err
			}
			return p.EmbeddingModel("m")
		}},
		"cohere": {`{"id":"x","embeddings":{"float":[]},"texts":[],"meta":{"billed_units":{"input_tokens":1}}}`, func(u string) (provider.EmbeddingModel, error) {
			return cohere.New(cohere.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
		"fireworks": {compat, func(u string) (provider.EmbeddingModel, error) {
			return fireworks.New(fireworks.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
		"mistral": {compat, func(u string) (provider.EmbeddingModel, error) {
			return mistral.New(mistral.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
		"ollama": {compat, func(u string) (provider.EmbeddingModel, error) {
			return ollama.New(ollama.Config{BaseURL: u}).EmbeddingModel("m")
		}},
		"openai": {compat, func(u string) (provider.EmbeddingModel, error) {
			return openai.New(openai.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
		"perplexity": {`{"object":"list","data":[],"model":"m"}`, func(u string) (provider.EmbeddingModel, error) {
			return perplexity.New(perplexity.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("pplx-embed-v1-4b")
		}},
		"together": {compat, func(u string) (provider.EmbeddingModel, error) {
			return together.New(together.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
		"voyage": {`{"object":"list","data":[],"model":"m","usage":{"total_tokens":1}}`, func(u string) (provider.EmbeddingModel, error) {
			return voyage.New(voyage.Config{APIKey: "k", BaseURL: u}).EmbeddingModel("m")
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			m, err := tc.mk(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("DoEmbed panicked: %v", r)
				}
			}()
			_, err = m.DoEmbed(context.Background(), "hi", nil)
			// TS embed(): InvalidResponseDataError "No embedding generated."
			var invalid *providererrors.InvalidResponseDataError
			if !errors.As(err, &invalid) || invalid.Message != "No embedding generated." {
				t.Fatalf("DoEmbed with no embeddings: err = %T %v, want InvalidResponseDataError \"No embedding generated.\"", err, err)
			}
		})
	}
}

// TestDoEmbedDelegationUsesEmbedSingle statically verifies that any provider
// DoEmbed method that delegates to DoEmbedMany goes through
// providerutils.EmbedSingle instead of hand-unwrapping result.Embeddings[0].
func TestDoEmbedDelegationUsesEmbedSingle(t *testing.T) {
	// Providers whose TS counterpart intentionally returns an empty embedding
	// instead of InvalidResponseDataError when predictions/data are empty.
	allowedDirectDelegation := map[string]bool{
		"googlevertex/embedding_model.go": true,
	}

	fset := token.NewFileSet()
	var violations []string

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if allowedDirectDelegation[filepath.ToSlash(path)] {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "DoEmbed" || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "DoEmbedMany" {
					return true
				}
				pos := fset.Position(call.Pos())
				violations = append(violations, pos.String()+": DoEmbed delegating to DoEmbedMany must call providerutils.EmbedSingle(ctx, m, input, opts) instead of hand-unwrapping Embeddings[0]")
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk pkg/providers: %v", err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}
